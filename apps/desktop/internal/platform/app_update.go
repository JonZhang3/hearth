package platform

import (
	"context"
	"errors"
	"net/url"
	"sync"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
)

// The packager sets this to the same repository as the MyGo update feed.
var releaseRepository = "JonZhang3/hearth"

// ApplicationReleaseURL uses the same version tags as the update feed.
func ApplicationReleaseURL(version string) string {
	return "https://github.com/" + releaseRepository + "/releases/tag/v" + url.PathEscape(version)
}

// ApplicationReleasesURL lists every release with its notes.
func ApplicationReleasesURL() string { return "https://github.com/" + releaseRepository + "/releases" }

// ApplicationIssuesURL is where users report problems.
func ApplicationIssuesURL() string { return "https://github.com/" + releaseRepository + "/issues" }

// ApplicationUpdateClient retains the signed SDK release selected by Check.
// It never constructs an install authority from a UI-provided version or URL.
type ApplicationUpdateClient struct {
	mu     sync.Mutex
	update *mygo.Update
	closed bool
}

func (client *ApplicationUpdateClient) Check(ctx context.Context) (*app.ApplicationUpdateRelease, error) {
	release, err := mygo.Updater.Check(ctx)
	if err != nil {
		return nil, err
	}
	client.mu.Lock()
	defer client.mu.Unlock()
	if client.closed {
		return nil, context.Canceled
	}
	client.update = release
	if release == nil {
		return nil, nil
	}
	return &app.ApplicationUpdateRelease{Version: release.Version, ReleaseURL: ApplicationReleaseURL(release.Version)}, nil
}

func (client *ApplicationUpdateClient) Prepare(ctx context.Context, progress func(c.AppUpdateProgress), preparing func()) (app.PreparedApplicationUpdate, error) {
	client.mu.Lock()
	release, closed := client.update, client.closed
	client.mu.Unlock()
	if closed {
		return nil, context.Canceled
	}
	if release == nil {
		return nil, errors.New("no checked application update")
	}
	started := time.Now()
	return release.Prepare(ctx, mygo.UpdatePreparationOptions{Preparing: preparing, Progress: func(downloaded, total int64) {
		value := c.AppUpdateProgress{Transferred: float64(downloaded), Total: float64(total)}
		if total > 0 {
			value.Percent = min(100, float64(downloaded)*100/float64(total))
		}
		if elapsed := time.Since(started).Seconds(); elapsed > 0 {
			value.BytesPerSecond = float64(downloaded) / elapsed
		}
		progress(value)
	}})
}

func (client *ApplicationUpdateClient) Close() {
	client.mu.Lock()
	client.closed, client.update = true, nil
	client.mu.Unlock()
}
