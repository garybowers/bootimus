package server

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"bootimus/internal/models"
)

func (server *Server) lockedMenuImages(mac string) (string, string, error) {
	images, err := server.bootImagesForClient(mac)
	if err != nil {
		return "", "", err
	}
	sort.SliceStable(images, func(first, second int) bool {
		if images[first].Order != images[second].Order {
			return images[first].Order < images[second].Order
		}
		return images[first].Name < images[second].Name
	})
	var items, sections strings.Builder
	for _, image := range images {
		if !image.Enabled || !image.BootMenuExempt {
			continue
		}
		name := ipxeText(image.Name)
		if image.BootPasswordRequired || image.BootPasswordHash != "" {
			name += " (image password)"
		}
		fmt.Fprintf(&items, "item public%d %s\n", image.ID, name)
		endpoint := url.URL{Scheme: "http", Host: net.JoinHostPort(strings.Trim(server.config.ServerAddr, "[]"), strconv.Itoa(server.config.HTTPPort)), Path: "/boot-menu-image"}
		endpoint.RawQuery = url.Values{"mac": {mac}, "image": {strconv.FormatUint(uint64(image.ID), 10)}}.Encode()
		fmt.Fprintf(&sections, ":public%d\nchain --autofree %s || goto image_failed\nisset ${localboot} && exit ||\ngoto start\n", image.ID, endpoint.String())
	}
	if items.Len() != 0 {
		sections.WriteString(":image_failed\necho Image unavailable. Return to the locked menu.\nsleep 1\ngoto start\n")
	}
	return items.String(), sections.String(), nil
}

func (server *Server) scheduledBoot(mac string) (*models.Image, bool) {
	if server.diskImages != nil {
		if job := server.diskImages.ActiveJob(mac); job != nil {
			return nil, true
		}
	}
	client, err := server.config.Storage.GetClient(mac)
	if err != nil || client.NextBootImage == "" {
		return nil, false
	}
	if _, san := models.ParseNextBootSAN(client.NextBootImage); san {
		return nil, false
	}
	pending, err := server.config.Storage.GetImage(client.NextBootImage)
	if err != nil {
		return nil, false
	}
	image, err := server.bootImageForClient(mac, pending.ID)
	if err != nil || image.BootPasswordRequired || image.BootPasswordHash != "" {
		return nil, false
	}
	return image, false
}

func (server *Server) lockedNextBoot(mac string) string {
	image, diskJob := server.scheduledBoot(mac)
	if image == nil && !diskJob {
		return ""
	}
	return fmt.Sprintf("chain --autofree %s?%s ||\n", server.bootEndpoint("/boot-menu-image"), url.Values{"mac": {mac}, "next": {"1"}}.Encode())
}

func (server *Server) answerLockedNextBoot(writer http.ResponseWriter, mac string, caller bootCaller) {
	image, diskJob := server.scheduledBoot(mac)
	switch {
	case diskJob:
		if caller.commit {
			server.logAndBroadcast("Client %s: disk imaging job pending - starting it from the locked menu", mac)
		}
		fmt.Fprint(writer, server.generateIPXEMenuWithAccess(nil, mac, 0, 0, bootMenuAccess{diskJob: true, draft: caller.draft, redact: caller.redact}))
	case image != nil:
		if caller.commit {
			server.logAndBroadcast("Client %s: next boot action set - booting %s from the locked menu", mac, image.Name)
		}
		server.serveBootMenuImage(writer, mac, image, bootMenuAccess{imageID: image.ID, draft: caller.draft, redact: caller.redact}, caller.commit)
	default:
		http.Error(writer, "Nothing is scheduled for this client", http.StatusForbidden)
	}
}

func (server *Server) handleBootMenuImage(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Cache-Control", "no-store")
	if request.Method != http.MethodGet {
		writer.Header().Set("Allow", http.MethodGet)
		http.Error(writer, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	server.answerBootMenuImage(writer, request.URL.Query(), bootCaller{commit: true})
}

func (server *Server) answerBootMenuImage(writer http.ResponseWriter, fields url.Values, caller bootCaller) {
	writer.Header().Set("Content-Type", "text/plain; charset=utf-8")
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	mac, valid := bootMAC(fields.Get("mac"))
	if valid && fields.Get("next") == "1" && server.config.Storage != nil {
		server.answerLockedNextBoot(writer, mac, caller)
		return
	}
	identifier, err := strconv.ParseUint(fields.Get("image"), 10, 32)
	if !valid || err != nil || identifier == 0 {
		http.Error(writer, "Invalid image selection", http.StatusBadRequest)
		return
	}
	if server.config.Storage == nil {
		http.Error(writer, "Image unavailable", http.StatusServiceUnavailable)
		return
	}
	image, err := server.bootImageForClient(mac, uint(identifier))
	if err != nil || !image.BootMenuExempt {
		http.Error(writer, "Image unavailable", http.StatusForbidden)
		return
	}
	if image.BootPasswordRequired || image.BootPasswordHash != "" {
		if image.BootPasswordHash == "" || server.bootAuthenticationURL() == "" {
			http.Error(writer, "Image password verification is unavailable", http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(writer, server.imagePasswordForm(mac, image.ID))
		return
	}
	server.serveBootMenuImage(writer, mac, image, bootMenuAccess{imageID: image.ID, draft: caller.draft, redact: caller.redact}, caller.commit)
}

func (server *Server) serveBootMenuImage(writer http.ResponseWriter, mac string, image *models.Image, access bootMenuAccess, commit bool) {
	writer.Header().Set("Content-Type", "text/plain; charset=utf-8")
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	if client, err := server.config.Storage.GetClient(mac); commit && err == nil && client.NextBootImage == image.Filename {
		if err := server.config.Storage.ClearNextBootImage(mac); err != nil {
			http.Error(writer, "Unable to confirm next boot", http.StatusServiceUnavailable)
			return
		}
	}
	fmt.Fprint(writer, server.generateIPXEMenuWithAccess([]models.Image{*image}, mac, image.ID, 0, access))
}
