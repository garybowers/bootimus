package download

import (
	"errors"
	"net/http"
)

const maxRedirects = 10

var ErrUnsafeRedirect = errors.New("the server redirected to an address that cannot be used")

func SafeRedirect(request *http.Request, via []*http.Request) error {
	if len(via) >= maxRedirects {
		return ErrUnsafeRedirect
	}
	first, previous := via[0].URL, via[len(via)-1].URL
	encrypted := request.URL.Scheme == "https"
	if !encrypted && (request.URL.Scheme != "http" || previous.Scheme == "https") {
		return ErrUnsafeRedirect
	}
	request.Header.Del("Referer")
	if request.URL.User == nil && request.URL.Host == first.Host {
		request.URL.User = first.User
	}
	return nil
}
