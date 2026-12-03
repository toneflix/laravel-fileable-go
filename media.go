package fileable

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/event"
	"go.laravel.com/storage"
	"go.laravel.com/urls"
	"go.laravel.com/web"
)

// ErrUnknownCollection matches the error for a collection that doesn't exist.
var ErrUnknownCollection = errors.New("fileable: unknown collection")

// ErrInvalidEncoding matches the error for an encoded file that isn't base64.
var ErrInvalidEncoding = errors.New("fileable: the encoded file is not valid base64")

// Media saves, finds, serves and deletes the files of a collection, the
// counterpart of PHP's Media class. It is the package's service, and all its
// methods are safe for concurrent use.
type Media struct {
	configure []func(cfg *Config)
	cfg       Config

	mu          sync.RWMutex
	collections map[string]Collection
}

// Saved is a file saved by [Media.Save].
type Saved struct {
	// NewName is the file's new name in its collection.
	NewName string `json:"new_name"`
	// OriginalName is the file's name on the user's computer.
	OriginalName string `json:"original_name"`
}

// FileSaved is dispatched after [Media] saves a file.
type FileSaved struct {
	// Collection is the collection the file was saved in.
	Collection string
	// FileInfo holds the saved file's details.
	FileInfo MediaInfo
	// FileName is the file's name on the user's computer, or the new name for
	// encoded files.
	FileName string
}

// resolved is a collection found by name, with the disk that holds it.
type resolved struct {
	name       string
	collection Collection
	diskName   string
}

// Config returns the settings the package was installed with.
func (m *Media) Config() Config {
	return m.cfg
}

// AddCollection adds a collection at runtime, replacing any collection with
// the same name.
func (m *Media) AddCollection(name string, collection Collection) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.collections == nil {
		m.collections = map[string]Collection{}
	}

	m.collections[name] = collection
}

// Collection returns the collection with the given name.
func (m *Media) Collection(name string) (Collection, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	collection, ok := m.collections[name]

	return collection, ok
}

// CollectionNames returns the name of every collection, sorted.
func (m *Media) CollectionNames() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()

	return slices.Sorted(maps.Keys(m.collections))
}

// GetMedia returns the URL of a file in a collection. Without a stored file,
// it is the collection's default file, then the package's default media. src
// may name its collection as "collection:file", and a full URL is returned as
// it is.
func (m *Media) GetMedia(ctx context.Context, collection, src string) (string, error) {
	if strings.Contains(src, ":") && !strings.Contains(src, "http") {
		collection, src, _ = strings.Cut(src, ":")
	}

	res, err := m.resolve(collection)
	if err != nil {
		return "", err
	}

	if isURL(src) {
		return src, nil
	}

	disk := m.disk(res)
	path := join(res.collection.Path, src)

	if src == "" {
		return m.defaultURL(ctx, res, disk)
	}

	stored, err := m.stored(ctx, res, disk, path)
	if err != nil || !stored {
		if err != nil {
			return "", err
		}

		return m.defaultURL(ctx, res, disk)
	}

	switch {
	case !isPrivate(res.name):
		return m.url(ctx, res, disk, path, false)
	case !m.isLocal(ctx, res.diskName):
		return m.url(ctx, res, disk, path, true)
	default:
		return m.fileLink(ctx, path, res.collection.Secure)
	}
}

// GetMediaLegacy is [Media.GetMedia] taking only the file name from src, for
// files saved with their directory before the collection existed.
func (m *Media) GetMediaLegacy(ctx context.Context, collection, src string) (string, error) {
	if index := strings.LastIndex(src, "/"); index >= 0 {
		src = src[index+1:]
	}

	return m.GetMedia(ctx, collection, src)
}

// Exists reports whether a file is stored in a collection.
func (m *Media) Exists(ctx context.Context, collection, src string) (bool, error) {
	res, err := m.resolve(collection)
	if err != nil || src == "" {
		return false, err
	}

	return m.disk(res).Exists(ctx, join(res.collection.Path, src))
}

// GetPath returns the path of a file on its disk, or of the default file when
// it isn't stored. A full URL gives its path.
func (m *Media) GetPath(ctx context.Context, collection, src string) (string, error) {
	res, err := m.resolve(collection)
	if err != nil {
		return "", err
	}

	if isURL(src) {
		return urlPath(src), nil
	}

	disk := m.disk(res)

	if src != "" {
		stored, err := m.stored(ctx, res, disk, join(res.collection.Path, src))
		if err != nil {
			return "", err
		}

		if stored {
			return join(res.collection.Path, src), nil
		}
	}

	def := res.collection.Default
	if isURL(def) {
		return urlPath(def), nil
	}

	if def != "" {
		stored, err := m.stored(ctx, res, disk, join(res.collection.Path, def))
		if err != nil {
			return "", err
		}

		if stored {
			return join(res.collection.Path, def), nil
		}
	}

	return m.cfg.DefaultMedia, nil
}

// DefaultMedia returns the URL of a collection's default file.
func (m *Media) DefaultMedia(ctx context.Context, collection string) (string, error) {
	res, err := m.resolve(collection)
	if err != nil {
		return "", err
	}

	return m.defaultURL(ctx, res, m.disk(res))
}

// Save stores an uploaded file in a collection under a new name from the file
// name pattern, and deletes the old file. Images are cropped to the
// collection's size. It dispatches [FileSaved] once the file is stored.
func (m *Media) Save(ctx context.Context, collection string, file *web.Upload, old string) (Saved, error) {
	res, err := m.resolve(collection)
	if err != nil {
		return Saved{}, err
	}

	disk := m.disk(res)

	if err := m.deleteOld(ctx, res, disk, old); err != nil {
		return Saved{}, err
	}

	extension := file.Extension()
	if extension == "" {
		extension = clientExtension(file.Name)
	}

	saved := Saved{
		NewName:      GenerateStringFromPattern(m.cfg.FileNamePattern) + "." + strings.ToLower(extension),
		OriginalName: file.Name,
	}
	contentType := file.ContentType()

	if res.collection.Width > 0 && strings.HasPrefix(contentType, "image/") && !strings.Contains(contentType, "svg") {
		if err := m.saveCropped(ctx, res, disk, file, saved.NewName); err != nil {
			return Saved{}, err
		}
	} else if _, err := file.StoreAs(ctx, disk, strings.Trim(res.collection.Path, "/"), saved.NewName); err != nil {
		return Saved{}, err
	}

	return saved, m.dispatchSaved(ctx, res, saved)
}

// SaveEncoded stores a base64 encoded file, such as a
// "data:image/png;base64,..." URL, in a collection, and deletes the old file.
// It returns the new file name, or "" for an empty string.
func (m *Media) SaveEncoded(ctx context.Context, collection, encoded, old string) (string, error) {
	if encoded == "" {
		return "", nil
	}

	res, err := m.resolve(collection)
	if err != nil {
		return "", err
	}

	disk := m.disk(res)

	if err := m.deleteOld(ctx, res, disk, old); err != nil {
		return "", err
	}

	header, data, found := strings.Cut(encoded, "base64,")
	if !found {
		header, data = "", encoded
	}

	contents, err := base64.StdEncoding.DecodeString(strings.TrimSpace(data))
	if err != nil {
		return "", ErrInvalidEncoding
	}

	name := GenerateStringFromPattern(m.cfg.FileNamePattern) + "." + encodedExtension(contents, header)

	if err := disk.Put(ctx, join(res.collection.Path, name), contents); err != nil {
		return "", err
	}

	return name, m.dispatchSaved(ctx, res, Saved{NewName: name, OriginalName: name})
}

// Delete removes a file from a collection, keeping any file named
// default.png, and returns the file's path on its disk.
func (m *Media) Delete(ctx context.Context, collection, src string) (string, error) {
	res, err := m.resolve(collection)
	if err != nil {
		return "", err
	}

	return join(res.collection.Path, src), m.deleteOld(ctx, res, m.disk(res), src)
}

// MediaInfo returns the details of a file in a collection: its URL, type,
// size, path and file links.
func (m *Media) MediaInfo(ctx context.Context, collection, src string) (MediaInfo, error) {
	if src == "" {
		return MediaInfo{}, nil
	}

	if isURL(src) {
		return newMediaInfo(src, src, mimeFromName(src), 0, src, src), nil
	}

	res, err := m.resolve(collection)
	if err != nil {
		return MediaInfo{}, err
	}

	disk := m.disk(res)

	path, err := m.GetPath(ctx, collection, src)
	if err != nil {
		return MediaInfo{}, err
	}

	link, err := m.GetMedia(ctx, collection, src)
	if err != nil {
		return MediaInfo{}, err
	}

	mime := mimeFromName(path)
	var size int64
	var dynamicLink, secureLink string

	if m.isLocal(ctx, res.diskName) {
		if exists, err := disk.Exists(ctx, path); err != nil {
			return MediaInfo{}, err
		} else if exists {
			if size, err = disk.Size(ctx, path); err != nil {
				return MediaInfo{}, err
			}
		}

		if dynamicLink, err = m.fileLink(ctx, path, false); err != nil {
			return MediaInfo{}, err
		}

		if secureLink, err = m.fileLink(ctx, path, true); err != nil {
			return MediaInfo{}, err
		}
	} else {
		dynamicLink = link

		if secureLink, err = m.url(ctx, res, disk, path, true); err != nil {
			return MediaInfo{}, err
		}
	}

	info := newMediaInfo(link, src, mime, size, dynamicLink, secureLink)
	info.Path = path

	return info, nil
}

// DynamicFile serves a file from a {file} route parameter, the Base64URL
// encoded path of a file in a collection. Remote disks redirect to a
// temporary URL. When secure is false, files of secure collections are
// refused.
func (m *Media) DynamicFile(r *web.Request, file string, secure bool) *web.Response {
	decoded, ok := Base64URLDecode(file)
	if !ok {
		return web.Abort(http.StatusNotFound)
	}

	path := strings.TrimLeft(string(decoded), "/")
	res, ok := m.resolvePath(path)

	if !ok || (res.collection.Secure && !secure) {
		return web.Abort(http.StatusNotFound)
	}

	disk := m.disk(res)

	if !m.isLocal(r, res.diskName) {
		link, err := disk.TemporaryURL(r, path, m.ttl())
		if err != nil {
			return web.Fail(err)
		}

		return withCORS(web.Redirect(link))
	}

	return withCORS(web.DiskFile(disk, path))
}

// ResizeResponse finds an image named file in the public collections and
// crops it to a size from ImageSizes, given by name or as "width" or
// "widthxheight". Unknown sizes use md.
func (m *Media) ResizeResponse(r *web.Request, file, size string) *web.Response {
	if file == "" || strings.ContainsAny(file, `/\`) || strings.Contains(file, "..") {
		return web.Abort(http.StatusNotFound)
	}

	contents, mime, err := m.findImage(r, file)
	if err != nil {
		return web.Fail(err)
	}

	if contents == nil {
		return web.Abort(http.StatusNotFound)
	}

	width, height := m.dimensions(size)

	resized, err := cover(contents, mime, width, height)
	if err != nil {
		resized = contents
	}

	return withCORS(web.Stream(func(w io.Writer) error {
		_, err := w.Write(resized)

		return err
	}).WithHeader("Content-Type", mime))
}

// Disk returns the disk of a collection.
func (m *Media) Disk(collection string) (*storage.Disk, error) {
	res, err := m.resolve(collection)
	if err != nil {
		return nil, err
	}

	return m.disk(res), nil
}

func (m *Media) showSecure(r *web.Request) *web.Response {
	return m.DynamicFile(r, r.PathValue("file"), true)
}

func (m *Media) showOpen(r *web.Request) *web.Response {
	return m.DynamicFile(r, r.PathValue("file"), false)
}

func (m *Media) showResponsive(r *web.Request) *web.Response {
	return m.ResizeResponse(r, r.PathValue("file"), r.PathValue("size"))
}

func (m *Media) resolve(name string) (resolved, error) {
	collection, ok := m.Collection(name)
	if !ok {
		return resolved{}, fmt.Errorf("%w: %s", ErrUnknownCollection, name)
	}

	return m.resolved(name, collection), nil
}

func (m *Media) resolved(name string, collection Collection) resolved {
	disk := collection.Disk

	if disk == "" && isPrivate(name) {
		disk = m.cfg.PrivateDisk
	} else if disk == "" {
		disk = m.cfg.PublicDisk
	}

	return resolved{name: name, collection: collection, diskName: disk}
}

// resolvePath finds the collection whose directory holds path, preferring the
// deepest directory.
func (m *Media) resolvePath(path string) (resolved, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	best, bestName, found := Collection{}, "", false

	for name, collection := range m.collections {
		directory := strings.Trim(collection.Path, "/")
		rest, ok := strings.CutPrefix(path, directory)

		if directory == "" || !ok || !strings.HasPrefix(rest, "/") || strings.Contains(rest, "/../") {
			continue
		}

		if !found || len(directory) > len(strings.Trim(best.Path, "/")) || (len(directory) == len(strings.Trim(best.Path, "/")) && name < bestName) {
			best, bestName, found = collection, name, true
		}
	}

	if !found {
		return resolved{}, false
	}

	return m.resolved(bestName, best), true
}

func (m *Media) disk(res resolved) *storage.Disk {
	return storage.Use(res.diskName)
}

func (m *Media) isLocal(ctx context.Context, disk string) bool {
	cfg, ok := config.From(ctx).Filesystems.Disks[disk]
	if !ok {
		return true
	}

	switch cfg.(type) {
	case config.LocalDisk, *config.LocalDisk:
		return true
	default:
		return false
	}
}

func (m *Media) ttl() time.Duration {
	return time.Duration(m.cfg.TemporaryURLTTL) * time.Minute
}

// stored reports whether a file is there. Remote disks aren't asked, since
// every check is a request to the bucket, and the stored name is trusted.
func (m *Media) stored(ctx context.Context, res resolved, disk *storage.Disk, path string) (bool, error) {
	if !m.isLocal(ctx, res.diskName) {
		return true, nil
	}

	return disk.Exists(ctx, path)
}

func (m *Media) deleteOld(ctx context.Context, res resolved, disk *storage.Disk, old string) error {
	if old == "" || old == "default.png" || isURL(old) {
		return nil
	}

	path := join(res.collection.Path, old)

	stored, err := m.stored(ctx, res, disk, path)
	if err != nil || !stored {
		return err
	}

	return disk.Delete(ctx, path)
}

// url returns a public URL, or a temporary URL on remote disks when signed
// or TemporaryURLs is on. Local disks without a public URL use the open file
// route.
func (m *Media) url(ctx context.Context, res resolved, disk *storage.Disk, path string, signed bool) (string, error) {
	local := m.isLocal(ctx, res.diskName)

	if !local && (signed || m.cfg.TemporaryURLs) {
		if link, err := disk.TemporaryURL(ctx, path, m.ttl()); err == nil {
			return link, nil
		}
	}

	link, err := disk.URL(ctx, path)
	if err != nil && local {
		return m.fileLink(ctx, path, res.collection.Secure)
	}

	return link, err
}

func (m *Media) defaultURL(ctx context.Context, res resolved, disk *storage.Disk) (string, error) {
	def := res.collection.Default

	if isURL(def) {
		return def, nil
	}

	if def != "" {
		path := join(res.collection.Path, def)

		stored, err := m.stored(ctx, res, disk, path)
		if err != nil {
			return "", err
		}

		if stored {
			return m.url(ctx, res, disk, path, isPrivate(res.name))
		}
	}

	return urls.To(ctx, "/"+strings.TrimLeft(m.cfg.DefaultMedia, "/")), nil
}

func (m *Media) fileLink(ctx context.Context, path string, secure bool) (string, error) {
	name := OpenFileRoute
	if secure {
		name = SecureFileRoute
	}

	return urls.Route(ctx, name, "file", Base64URLEncode([]byte(path)))
}

func (m *Media) findImage(ctx context.Context, file string) ([]byte, string, error) {
	for _, name := range m.CollectionNames() {
		if isPrivate(name) {
			continue
		}

		res, err := m.resolve(name)
		if err != nil || !m.isLocal(ctx, res.diskName) {
			continue
		}

		path := join(res.collection.Path, file)
		mime := mimeFromName(path)

		if !strings.HasPrefix(mime, "image/") {
			return nil, "", nil
		}

		exists, err := m.disk(res).Exists(ctx, path)
		if err != nil {
			return nil, "", err
		}

		if exists {
			contents, err := m.disk(res).GetWithLimit(ctx, path, 64<<20)

			return contents, mime, err
		}
	}

	return nil, "", nil
}

func (m *Media) dimensions(size string) (int, int) {
	if value, ok := m.cfg.ImageSizes[size]; ok {
		size = value
	}

	if width, height, ok := parseSize(size); ok {
		return width, height
	}

	if width, height, ok := parseSize(m.cfg.ImageSizes["md"]); ok {
		return width, height
	}

	return 694, 694
}

func (m *Media) dispatchSaved(ctx context.Context, res resolved, saved Saved) error {
	info, err := m.MediaInfo(ctx, res.name, saved.NewName)
	if err != nil {
		return err
	}

	return event.Dispatch(ctx, FileSaved{Collection: res.name, FileInfo: info, FileName: saved.OriginalName})
}

func withCORS(res *web.Response) *web.Response {
	return res.
		WithHeader("Cross-Origin-Resource-Policy", "cross-origin").
		WithHeader("Access-Control-Allow-Origin", "*")
}

func urlsRoute(ctx context.Context, size, file string) (string, error) {
	return urls.Route(ctx, ResponsiveRoute, "size", size, "file", file)
}
