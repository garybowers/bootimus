package kubernetes

import (
	"context"
	"errors"

	"bootimus/internal/models"
)

const ArchAMD64 = "amd64"

var (
	ErrLinkRefused     = errors.New("the factory refused the login; paste the link again")
	ErrLinkUnsupported = errors.New("this kind of node image cannot be added from a link")
)

type LinkedImage struct {
	Image         models.NodeImage
	Assets        []Asset
	Authenticated bool
}

type LinkProvider interface {
	Provider
	ReadLink(ctx context.Context, link string) (*LinkedImage, error)
	ReadImage(ctx context.Context, image *models.NodeImage) (*LinkedImage, error)
	Address(image *models.NodeImage) string
	DefaultName(image *models.NodeImage) string
	JoinScript(image *models.NodeImage, client *models.Client, ctx BootContext) (string, error)
}

func GetLinkProvider(name string) (LinkProvider, bool) {
	provider, ok := providers[name].(LinkProvider)
	return provider, ok
}

func ReadLink(ctx context.Context, link string) (*LinkedImage, error) {
	err := ErrLinkUnsupported
	for _, name := range ProviderNames() {
		provider, ok := GetLinkProvider(name)
		if !ok {
			continue
		}
		var linked *LinkedImage
		if linked, err = provider.ReadLink(ctx, link); err == nil {
			return linked, nil
		}
	}
	return nil, err
}

func Arch(image *models.NodeImage) string {
	if image.Arch == "" {
		return ArchAMD64
	}
	return image.Arch
}

func PublicReference(image *models.NodeImage) bool {
	if _, linked := GetLinkProvider(image.Provider); !linked {
		return true
	}
	return !image.SelfJoining && image.KernelArgs != ""
}
