package fileable

import "strings"

// MediaInfo holds the details of a stored file, from [Media.MediaInfo]. It
// encodes to JSON with the same keys as PHP's mediaInfo() array.
type MediaInfo struct {
	// URL is the file's URL.
	URL string `json:"url"`
	// Ext is the file's extension.
	Ext string `json:"ext"`
	// Type is the mime type's subtype for application/* files, and its type
	// otherwise.
	Type string `json:"type"`
	// Mime is the file's mime type.
	Mime string `json:"mime"`
	// Size is the file's size in bytes, or 0 on remote disks.
	Size int64 `json:"size"`
	// Path is the file's path on its disk.
	Path string `json:"path"`
	// IsImage reports whether the file is an image.
	IsImage bool `json:"isImage"`
	// DynamicLink goes through the open file route, or is the file's URL on
	// remote disks.
	DynamicLink string `json:"dynamicLink"`
	// SecureLink goes through the secure file route, or is a temporary URL on
	// remote disks.
	SecureLink string `json:"secureLink"`
}

func newMediaInfo(link, src, mime string, size int64, dynamicLink, secureLink string) MediaInfo {
	major, minor, _ := strings.Cut(mime, "/")
	kind := major

	if major == "application" {
		kind = minor
	}

	ext := src
	if index := strings.LastIndex(src, "."); index >= 0 {
		ext = src[index+1:]
	}

	return MediaInfo{
		URL:         link,
		Ext:         ext,
		Type:        kind,
		Mime:        mime,
		Size:        size,
		Path:        src,
		IsImage:     strings.Contains(mime, "image"),
		DynamicLink: dynamicLink,
		SecureLink:  secureLink,
	}
}
