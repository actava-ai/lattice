package daytonax

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/pool"
)

// buildTimeout bounds the wait for an image build.
const buildTimeout = 45 * time.Minute

// image is Daytona's image record.
type image struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Status    string `json:"status"` // pending, building, ready, failed
	Error     string `json:"error"`  // the build failure reason; null unless failed
	LastBuild *struct {
		Status string `json:"status"`
		Error  string `json:"error"`
	} `json:"last_build"`
}

// buildError is a failed build's error text: its last build's, else the
// image's own.
func (im image) buildError() string {
	if im.LastBuild != nil && im.LastBuild.Error != "" {
		return im.LastBuild.Error
	}
	if im.Error != "" {
		return im.Error
	}
	return "no error text"
}

// dockerfile is a pool's image as an inline Dockerfile: its registry image
// with the pod's packages and its setup lines on top (an inline Dockerfile
// cannot COPY).
func dockerfile(cfg pool.Config) string {
	return "FROM " + cfg.Image + "\n" + strings.Join(cfg.ImageLines(), "\n") + "\n"
}

// imageName names a pool image by its Dockerfile's hash, so a pool reuses
// an image built once and a change of image or setup lines builds anew.
func imageName(cfg pool.Config) string {
	sum := sha256.Sum256([]byte(dockerfile(cfg)))
	return "lattice-" + hex.EncodeToString(sum[:])[:12]
}

// buildFailed is an image whose build failed, with Daytona's reason.
type buildFailed struct{ name, why string }

func (e *buildFailed) Error() string {
	return fmt.Sprintf("image %s failed to build: %s (fix the pool's image or setup lines, which names a new image, or delete image %s in Daytona's dashboard and try again)", e.name, e.why, e.name)
}

// ensureImage makes sure the image name is built from df: an image of
// that name is used as it is, else one is built, and the wait ends when it
// is ready or failed; a build goes to region when one is set. An image
// found failed (left by an earlier build, and
// named by the Dockerfile's hash, so it would block the pool for good) is
// deleted and built once more.
func (c *Client) ensureImage(ctx context.Context, name, df, region string) error {
	var im image
	err := c.call(ctx, request{method: http.MethodGet, url: "/images/" + url.PathEscape(name), out: &im, retry: true})
	switch {
	case err == nil && im.Status == "failed":
		c.deleteImage(ctx, name, im)
		if im, err = c.buildImage(ctx, name, df, region); err != nil {
			return err
		}
	case err == nil:
	case statusOf(err) == http.StatusNotFound:
		if im, err = c.buildImage(ctx, name, df, region); err != nil {
			return err
		}
	default:
		return fmt.Errorf("find image %s: %w", name, err)
	}
	return c.waitImage(ctx, name, im)
}

// buildImage asks Daytona to build name from df, in region when it is
// set; a name taken means another process builds it, and its build is the
// one waited for.
func (c *Client) buildImage(ctx context.Context, name, df, region string) (image, error) {
	body := map[string]string{"name": name, "dockerfile": df}
	if region != "" {
		body["region_id"] = region
	}
	var im image
	err := c.call(ctx, request{method: http.MethodPost, url: "/images", body: body, out: &im})
	if codeOf(err) == "IMAGE_NAME_TAKEN" {
		return image{Name: name}, nil
	}
	if err != nil {
		return im, fmt.Errorf("build image %s: %w", name, err)
	}
	return im, nil
}

// deleteImage deletes a failed image so its name can be built again. A
// delete that fails is logged: the build that follows says what is wrong.
func (c *Client) deleteImage(ctx context.Context, name string, im image) {
	ref := im.ID
	if ref == "" {
		ref = name
	}
	if err := c.call(ctx, request{method: http.MethodDelete, url: "/images/" + url.PathEscape(ref)}); err != nil {
		logx.For("daytona").Warn("delete a failed image", "image", name, "err", err)
	}
}

// waitImage polls im until it is ready or failed.
func (c *Client) waitImage(ctx context.Context, name string, im image) error {
	ctx, cancel := context.WithTimeout(ctx, buildTimeout)
	defer cancel()
	ref := im.ID
	if ref == "" {
		ref = name
	}
	for polled := false; ; polled = true {
		switch im.Status {
		case "ready":
			return nil
		case "failed":
			return &buildFailed{name: name, why: im.buildError()}
		}
		if polled { // the poll waits on Daytona's side; this is in case it does not
			if err := sleep(ctx, c.poll); err != nil {
				return fmt.Errorf("image %s: still %s: %w", name, im.Status, err)
			}
		}
		err := c.call(ctx, request{method: http.MethodGet, url: "/images/" + url.PathEscape(ref) + "?wait=ready&timeout_ms=60000", out: &im, retry: true})
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				return fmt.Errorf("image %s: not built after %s: %w", name, buildTimeout, err)
			}
			return fmt.Errorf("image %s: %w", name, err)
		}
	}
}
