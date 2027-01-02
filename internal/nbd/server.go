package nbd

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/url"
	"os"
	"time"

	"bootimus/internal/netbind"
	"bootimus/internal/pathsafe"
)

const (
	handshakeMagic   = uint64(0x4e42444d41474943)
	optionMagic      = uint64(0x49484156454f5054)
	optionReplyMagic = uint64(0x0003e889045565a9)
	requestMagic     = uint32(0x25609513)
	replyMagic       = uint32(0x67446698)

	handshakeFixed    = uint16(1)
	handshakeNoZeroes = uint16(2)

	optionExportName = uint32(1)
	optionAbort      = uint32(2)
	optionInfo       = uint32(6)
	optionGo         = uint32(7)

	replyAck         = uint32(1)
	replyInfo        = uint32(3)
	replyUnsupported = uint32(1<<31 | 1)
	replyInvalid     = uint32(1<<31 | 3)
	replyUnknown     = uint32(1<<31 | 6)
	infoExport       = uint16(0)
	exportReadOnly   = uint16(1 | 2)

	commandRead       = uint16(0)
	commandWrite      = uint16(1)
	commandDisconnect = uint16(2)
	errorPermission   = uint32(1)
	errorInvalid      = uint32(22)

	maxOptionLength  = 8 << 10
	maxOptions       = 32
	maxReadLength    = 64 << 20
	handshakeTimeout = 30 * time.Second
)

var errEnded = errors.New("the client ended the handshake")

type Server struct {
	isoDir        string
	port          int
	bindInterface string
	listener      net.Listener
}

func NewServer(isoDir string, port int, bindInterface string) *Server {
	return &Server{isoDir: isoDir, port: port, bindInterface: bindInterface}
}

func (s *Server) Start() error {
	addr := fmt.Sprintf(":%d", s.port)
	listener, err := netbind.Listen(s.bindInterface, "tcp", addr)
	if err != nil {
		return fmt.Errorf("failed to start NBD server: %w", err)
	}
	s.listener = listener
	log.Printf("NBD server listening on %s", addr)
	return s.serve(listener)
}

func (s *Server) serve(listener net.Listener) error {
	for {
		conn, err := listener.Accept()
		if errors.Is(err, net.ErrClosed) {
			return nil
		}
		if err != nil {
			log.Printf("NBD: accept error: %v", err)
			time.Sleep(100 * time.Millisecond)
			continue
		}
		go s.handleClient(conn)
	}
}

func (s *Server) Stop() error {
	if s.listener != nil {
		return s.listener.Close()
	}
	return nil
}

func (s *Server) handleClient(conn net.Conn) {
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(handshakeTimeout))
	file, name, err := s.negotiate(conn)
	if errors.Is(err, errEnded) || errors.Is(err, io.EOF) {
		return
	}
	if err != nil {
		log.Printf("NBD: handshake with %s failed: %v", conn.RemoteAddr(), err)
		return
	}
	defer file.Close()
	conn.SetDeadline(time.Time{})
	info, err := file.Stat()
	if err != nil {
		log.Printf("NBD: cannot read %q: %v", name, err)
		return
	}
	log.Printf("NBD: serving %q to %s", name, conn.RemoteAddr())
	if err := serveReads(conn, file, info.Size()); err != nil {
		log.Printf("NBD: client %s: %v", conn.RemoteAddr(), err)
	}
}

func send(conn io.Writer, values ...any) error {
	var message []byte
	for _, value := range values {
		var err error
		if message, err = binary.Append(message, binary.BigEndian, value); err != nil {
			return err
		}
	}
	_, err := conn.Write(message)
	return err
}

func (s *Server) openExport(name string) (*os.File, int64, error) {
	file, info, err := pathsafe.OpenImage(s.isoDir, name)
	if err != nil {
		if decoded, decodeErr := url.PathUnescape(name); decodeErr == nil && decoded != name {
			file, info, err = pathsafe.OpenImage(s.isoDir, decoded)
		}
	}
	if err != nil {
		return nil, 0, err
	}
	if info.IsDir() {
		file.Close()
		return nil, 0, errors.New("not a file")
	}
	return file, info.Size(), nil
}

func (s *Server) negotiate(conn net.Conn) (*os.File, string, error) {
	if err := send(conn, handshakeMagic, optionMagic, handshakeFixed|handshakeNoZeroes); err != nil {
		return nil, "", err
	}
	var clientFlags uint32
	if err := binary.Read(conn, binary.BigEndian, &clientFlags); err != nil {
		return nil, "", err
	}
	noZeroes := clientFlags&uint32(handshakeNoZeroes) != 0
	for range maxOptions {
		var option struct {
			Magic  uint64
			Type   uint32
			Length uint32
		}
		if err := binary.Read(conn, binary.BigEndian, &option); err != nil {
			return nil, "", err
		}
		if option.Magic != optionMagic {
			return nil, "", errors.New("invalid option")
		}
		if option.Length > maxOptionLength {
			return nil, "", fmt.Errorf("an option of %d bytes is too long", option.Length)
		}
		data := make([]byte, option.Length)
		if _, err := io.ReadFull(conn, data); err != nil {
			return nil, "", err
		}
		reply := func(kind uint32, payload []byte) error {
			return send(conn, optionReplyMagic, option.Type, kind, uint32(len(payload)), payload)
		}
		switch option.Type {
		case optionExportName:
			name := string(data)
			file, size, err := s.openExport(name)
			if err != nil {
				return nil, "", fmt.Errorf("no image %q", name)
			}
			padding := make([]byte, 124)
			if noZeroes {
				padding = nil
			}
			if err := send(conn, uint64(size), exportReadOnly, padding); err != nil {
				file.Close()
				return nil, "", err
			}
			return file, name, nil
		case optionInfo, optionGo:
			name, ok := requestedExport(data)
			if !ok {
				if err := reply(replyInvalid, nil); err != nil {
					return nil, "", err
				}
				continue
			}
			file, size, err := s.openExport(name)
			if err != nil {
				log.Printf("NBD: %s asked for %q, which is not an image", conn.RemoteAddr(), name)
				if err := reply(replyUnknown, nil); err != nil {
					return nil, "", err
				}
				continue
			}
			details, _ := binary.Append(nil, binary.BigEndian, struct {
				Type  uint16
				Size  uint64
				Flags uint16
			}{infoExport, uint64(size), exportReadOnly})
			err = errors.Join(reply(replyInfo, details), reply(replyAck, nil))
			if err == nil && option.Type == optionGo {
				return file, name, nil
			}
			file.Close()
			if err != nil {
				return nil, "", err
			}
		case optionAbort:
			reply(replyAck, nil)
			return nil, "", errEnded
		default:
			if err := reply(replyUnsupported, nil); err != nil {
				return nil, "", err
			}
		}
	}
	return nil, "", errors.New("too many options")
}

func requestedExport(data []byte) (string, bool) {
	if len(data) < 6 {
		return "", false
	}
	length := binary.BigEndian.Uint32(data)
	if uint64(length) > uint64(len(data)-6) {
		return "", false
	}
	return string(data[4 : 4+length]), true
}

func serveReads(conn net.Conn, file *os.File, size int64) error {
	for {
		var request struct {
			Magic  uint32
			Flags  uint16
			Type   uint16
			Handle uint64
			Offset uint64
			Length uint32
		}
		if err := binary.Read(conn, binary.BigEndian, &request); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		if request.Magic != requestMagic {
			return errors.New("invalid request")
		}
		switch request.Type {
		case commandRead:
			if request.Length > maxReadLength || request.Offset > uint64(size) || uint64(request.Length) > uint64(size)-request.Offset {
				if err := send(conn, replyMagic, errorInvalid, request.Handle); err != nil {
					return err
				}
				continue
			}
			if err := send(conn, replyMagic, uint32(0), request.Handle); err != nil {
				return err
			}
			if _, err := io.Copy(conn, io.NewSectionReader(file, int64(request.Offset), int64(request.Length))); err != nil {
				return err
			}
		case commandDisconnect:
			return nil
		case commandWrite:
			return errors.New("a write to a read-only image")
		default:
			if err := send(conn, replyMagic, errorPermission, request.Handle); err != nil {
				return err
			}
		}
	}
}
