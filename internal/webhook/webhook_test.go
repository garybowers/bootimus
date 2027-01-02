package webhook

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"bootimus/internal/storage/storagetest"
)

func TestLogsLeaveOutTheAddress(t *testing.T) {
	var out bytes.Buffer
	log.SetOutput(&out)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	code := http.StatusOK
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }))
	n := New(storagetest.New(t))
	address := receiver.URL + "/services/T000/hidden-part?key=hidden-part"
	n.deliver(address, Event{Event: "test"})
	code = http.StatusBadGateway
	n.deliver(address, Event{Event: "test"})
	receiver.Close()
	n.deliver(address, Event{Event: "test"})
	n.deliver("http://bad host/hidden-part", Event{Event: "test"})
	if got := out.String(); strings.Contains(got, "hidden-part") || strings.Count(got, "webhook:") != 4 {
		t.Fatalf("log = %s", got)
	}
}
