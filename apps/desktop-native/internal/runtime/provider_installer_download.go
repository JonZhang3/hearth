package runtime

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const providerInstallerDownloadLimit = 2 * 1024 * 1024

// DownloadProviderInstaller downloads a previously selected installer URL in
// full before execution. It negotiates gzip and preserves both compressed
// Content-Length and decoded-byte limits. This function never executes content.
func DownloadProviderInstaller(client *http.Client, scriptURL string) ([]byte, error) {
	return downloadProviderInstaller(client, scriptURL, 30*time.Second)
}
func downloadProviderInstaller(client *http.Client, scriptURL string, timeout time.Duration) ([]byte, error) {
	if client == nil {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		// Node fetch does not inherit Go's automatic environment proxy behavior.
		transport.Proxy = nil
		transport.DisableCompression = true
		defer transport.CloseIdleConnections()
		client = &http.Client{Transport: transport}
	}
	// Follow Fetch's maximum of twenty redirects, rather than Go's default ten.
	configured := *client
	configured.CheckRedirect = func(_ *http.Request, via []*http.Request) error {
		if len(via) > 20 {
			return errors.New("installer download exceeded redirect limit")
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, scriptURL, nil)
	if err != nil {
		return nil, err
	}
	// Explicit negotiation keeps net/http from removing compressed Content-Length
	// before the original declared-size guard can inspect it.
	request.Header.Set("Accept-Encoding", "gzip")
	response, err := configured.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return nil, errors.New("This operation was aborted")
		}
		return nil, errors.New("fetch failed")
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("Installer download failed with HTTP %d.", response.StatusCode)
	}
	if declared, err := strconv.ParseFloat(response.Header.Get("Content-Length"), 64); err == nil && !math.IsInf(declared, 0) && declared > providerInstallerDownloadLimit {
		return nil, errors.New("Installer script exceeded the allowed size.")
	}
	if response.Body == nil || response.StatusCode == http.StatusNoContent || response.StatusCode == http.StatusResetContent {
		return nil, errors.New("Installer download returned an empty response.")
	}
	var reader io.Reader = response.Body
	encoding := strings.ToLower(strings.TrimSpace(response.Header.Get("Content-Encoding")))
	switch encoding {
	case "", "identity":
	case "gzip", "x-gzip":
		decoded, err := gzip.NewReader(response.Body)
		if err != nil {
			return nil, installerBodyReadError(ctx)
		}
		defer func() { _ = decoded.Close() }()
		reader = decoded
	default:
		return nil, fmt.Errorf("unsupported installer response encoding: %s", encoding)
	}
	body, err := io.ReadAll(io.LimitReader(reader, providerInstallerDownloadLimit+1))
	if err != nil {
		return nil, installerBodyReadError(ctx)
	}
	if len(body) > providerInstallerDownloadLimit {
		cancel()
		return nil, errors.New("Installer script exceeded the allowed size.")
	}
	return body, nil
}

func installerBodyReadError(ctx context.Context) error {
	if ctx.Err() != nil {
		return errors.New("This operation was aborted")
	}
	return errors.New("terminated")
}
