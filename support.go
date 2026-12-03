package fileable

import (
	"encoding/base64"
	"math/rand/v2"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
)

const (
	letters      = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	alphanumeric = letters + "0123456789"
)

// GenerateStringFromPattern makes a string from a mask pattern. A is a random
// uppercase letter, a a random lowercase letter, 0 a random digit, X a random
// letter or digit, and - and _ are kept. Other characters are dropped.
func GenerateStringFromPattern(pattern string) string {
	var b strings.Builder

	for _, char := range pattern {
		switch char {
		case 'A':
			b.WriteByte(letters[rand.IntN(26)])
		case 'a':
			b.WriteByte(letters[26+rand.IntN(26)])
		case '0':
			b.WriteByte(byte('0' + rand.IntN(10)))
		case 'X':
			b.WriteByte(alphanumeric[rand.IntN(len(alphanumeric))])
		case '-', '_':
			b.WriteRune(char)
		}
	}

	return b.String()
}

// Base64URLEncode encodes data as unpadded Base64URL.
func Base64URLEncode(data []byte) string {
	return base64.RawURLEncoding.EncodeToString(data)
}

// Base64URLDecode decodes Base64URL data, with or without padding.
func Base64URLDecode(data string) ([]byte, bool) {
	decoded, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(data, "="))

	return decoded, err == nil
}

func isPrivate(name string) bool {
	return strings.HasPrefix(name, "private.")
}

// isURL reports whether value is an absolute URL.
func isURL(value string) bool {
	scheme, rest, ok := strings.Cut(value, "://")
	if !ok || scheme == "" || rest == "" {
		return false
	}

	for _, c := range scheme {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("+-.", c)) {
			return false
		}
	}

	return true
}

// urlPath returns the path part of a URL.
func urlPath(link string) string {
	_, rest, _ := strings.Cut(link, "://")

	index := strings.Index(rest, "/")
	if index < 0 {
		return "/"
	}

	p, _, _ := strings.Cut(rest[index:], "?")
	p, _, _ = strings.Cut(p, "#")

	return p
}

// mimeFromName returns the mime type for a file name, from its extension.
func mimeFromName(name string) string {
	if isURL(name) {
		name = urlPath(name)
	}

	kind := mime.TypeByExtension(path.Ext(name))
	if kind == "" {
		return "unknown/unknown"
	}

	kind, _, _ = strings.Cut(kind, ";")

	return kind
}

// join joins a collection directory and a file name into a disk path.
func join(directory, file string) string {
	directory = strings.Trim(directory, "/")
	file = strings.TrimLeft(file, "/")

	if directory == "" {
		return file
	}

	return directory + "/" + file
}

func clientExtension(name string) string {
	if ext := strings.TrimPrefix(path.Ext(name), "."); ext != "" {
		return ext
	}

	return "bin"
}

// encodedExtension picks the extension of decoded contents from their bytes,
// then from the data URL header.
func encodedExtension(contents []byte, header string) string {
	detected, _, _ := strings.Cut(http.DetectContentType(contents), ";")
	subtype := ""

	if detected != "application/octet-stream" && detected != "text/plain" {
		_, subtype, _ = strings.Cut(detected, "/")
	} else if _, rest, ok := strings.Cut(header, "/"); ok {
		subtype, _, _ = strings.Cut(rest, ";")
	}

	switch subtype {
	case "":
		return "png"
	case "svg+xml":
		return "svg"
	case "jpeg":
		return "jpg"
	case "plain":
		return "txt"
	case "octet-stream":
		return "bin"
	case "x-icon", "vnd.microsoft.icon":
		return "ico"
	default:
		return subtype
	}
}

// parseSize parses "width" or "widthxheight". A lone width gives a square.
func parseSize(size string) (int, int, bool) {
	w, h, found := strings.Cut(size, "x")
	if !found {
		h = w
	}

	width, err := strconv.Atoi(w)
	if err != nil || width <= 0 {
		return 0, 0, false
	}

	height, err := strconv.Atoi(h)
	if err != nil || height <= 0 {
		return 0, 0, false
	}

	return width, height, true
}
