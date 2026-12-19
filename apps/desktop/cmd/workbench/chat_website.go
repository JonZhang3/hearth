package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

type chatWebsiteResource struct {
	expires time.Time
	busy    bool
	title   string
	icon    n.ImageSource
}

func chatWebsiteURL(value string) *url.URL {
	parsed, err := url.Parse(value)
	if err != nil || parsed.User != nil || parsed.Hostname() == "" || len(value) > 4096 {
		return nil
	}
	parsed.Scheme = strings.ToLower(parsed.Scheme)
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil
	}
	parsed.Host = strings.ToLower(parsed.Host)
	if parsed.Port() == "80" && parsed.Scheme == "http" || parsed.Port() == "443" && parsed.Scheme == "https" {
		parsed.Host = strings.TrimSuffix(parsed.Host, ":"+parsed.Port())
	}
	if parsed.Path == "" {
		parsed.Path = "/"
	}
	parsed.Fragment, parsed.RawFragment = "", ""
	return parsed
}

func (d *desktop) chatWebsiteResource(method, key string, load bool) chatWebsiteResource {
	resources := d.chat.websites
	if resources == nil {
		resources = make(map[string]*chatWebsiteResource)
		d.chat.websites = resources
	}
	cacheKey := method + " " + key
	entry := resources[cacheKey]
	if entry == nil {
		if !load {
			return chatWebsiteResource{}
		}
		if len(resources) >= 256 {
			var oldest string
			var until time.Time
			for key, candidate := range resources {
				if !candidate.busy && (until.IsZero() || candidate.expires.Before(until)) {
					oldest, until = key, candidate.expires
				}
			}
			if oldest == "" {
				return chatWebsiteResource{}
			}
			delete(resources, oldest)
		}
		entry = &chatWebsiteResource{}
		resources[cacheKey] = entry
	}
	if load && !entry.busy && time.Now().After(entry.expires) {
		entry.busy = true
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			var result struct {
				Title string
				Icons []struct {
					MIME string
					Data []byte
				}
			}
			input := map[string]any{"url": key}
			err := d.client.Request(ctx, method, input, &result)
			var icon n.ImageSource
			if err == nil {
				for _, item := range result.Icons {
					if icon = decodeChatFavicon(item.MIME, item.Data); icon != nil {
						break
					}
				}
				if method == "website.favicon" && len(result.Icons) == 1 && icon == nil {
					input["discover"] = true
					result.Icons = nil
					if err := d.client.Request(ctx, method, input, &result); err == nil {
						for _, item := range result.Icons {
							if icon = decodeChatFavicon(item.MIME, item.Data); icon != nil {
								break
							}
						}
					}
				}
			}
			mygo.RunOnMain(func() {
				entry.busy, entry.title, entry.icon = false, result.Title, icon
				ttl := 5 * time.Minute
				if entry.title != "" || entry.icon != nil {
					ttl = time.Hour
				}
				entry.expires = time.Now().Add(ttl)
				d.window.Invalidate()
			})
		}()
	}
	return *entry
}

// iconImages lists the pictures in an ICO file, each of them a file of its own
// format.
func iconImages(data []byte) [][]byte {
	if len(data) < 6 || !bytes.Equal(data[:4], []byte{0, 0, 1, 0}) {
		return nil
	}
	var images [][]byte
	count := int(binary.LittleEndian.Uint16(data[4:6]))
	for i := 0; i < count && 6+16*(i+1) <= len(data); i++ {
		entry := data[6+16*i : 6+16*(i+1)]
		length := uint64(binary.LittleEndian.Uint32(entry[8:12]))
		start := uint64(binary.LittleEndian.Uint32(entry[12:16]))
		if start+length <= uint64(len(data)) {
			images = append(images, data[start:start+length])
		}
	}
	return images
}

func decodeChatFavicon(mime string, data []byte) n.ImageSource {
	if mime == "image/svg+xml" {
		// The Native SVG parser is a static renderer with no network loader.
		if svg, err := n.ParseSVG(data); err == nil {
			return svg
		}
		return nil
	}
	if mime == "image/x-icon" || mime == "image/vnd.microsoft.icon" {
		for _, entry := range iconImages(data) {
			if decoded := decodeChatFavicon("image/png", entry); decoded != nil {
				return decoded
			}
		}
		return nil
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width <= 0 || config.Height <= 0 || config.Width > 1024 || config.Height > 1024 {
		return nil
	}
	bitmap, err := n.DecodeBitmap(data)
	if err != nil {
		return nil
	}
	return bitmap
}

// Keep titles restricted to URL labels and preserve authored link text.
func (d *desktop) chatWebsitePresentation(href, label string, visible, streaming bool) (string, string, n.ImageSource) {
	page := chatWebsiteURL(href)
	if page == nil {
		return label, href, nil
	}
	origin := page.Scheme + "://" + page.Host
	icon := d.chatWebsiteResource("website.favicon", origin, visible).icon
	address := label
	if strings.HasPrefix(label, "www.") {
		address = page.Scheme + "://" + label
	}
	if same := chatWebsiteURL(address); label == href || same != nil && same.String() == page.String() {
		if title := d.chatWebsiteResource("website.title", page.String(), visible && !streaming).title; title != "" {
			return title, title + "\n" + href, icon
		}
	}
	return label, href, icon
}

func chatLinkLocation(target chatPathTarget) string {
	if target.line <= 0 {
		return target.full
	}
	location := target.full + ":" + strconv.Itoa(target.line)
	if target.column > 0 {
		location += ":" + strconv.Itoa(target.column)
	}
	return location
}
