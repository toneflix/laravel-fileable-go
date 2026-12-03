// Package fileable is a Laravel Go package that saves, serves and resizes the
// files of your models.
//
// It is the Go port of the toneflix/laravel-fileable PHP package. Install it
// with [New] in laravel.Options.Packages, then reach the service with [From]:
//
//	saved, err := fileable.From(r).Save(r, "avatar", form.Avatar, user.Avatar)
package fileable

import (
	"context"
	"maps"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/routing"
)

// Route names of the file routes, matching the PHP package's.
const (
	SecureFileRoute = "fileable.secure.file"
	OpenFileRoute   = "fileable.open.file"
	ResponsiveRoute = "imagecache"
)

// Collection is a named place where files are saved, such as avatar or
// private.images. Collections whose name starts with "private." are private:
// their files are served through the package's file routes.
type Collection struct {
	// Path is the directory on the disk, such as "avatars/".
	Path string
	// Default is the file used when a model has no file, relative to Path, or
	// a full URL.
	Default string
	// Width and Height are the size saved images are cropped to. Zero means
	// images are saved as they are.
	Width, Height int
	// Secure sends the private file links through the secure route.
	Secure bool
	// Disk names the disk that holds the files, instead of the package's
	// public or private disk.
	Disk string
}

// Config is the package's settings, the counterpart of PHP's
// config/toneflix-fileable.php.
type Config struct {
	// FileNamePattern makes new file names. A is a random uppercase letter, a
	// a lowercase letter, 0 a digit and X a letter or digit, and - and _ stay
	// as they are. FILEABLE_FILE_NAME_PATTERN sets it.
	FileNamePattern string
	// TemporaryURLs signs the links of remote disks, for private buckets.
	// FILEABLE_TEMPORARY_URLS sets it.
	TemporaryURLs bool
	// TemporaryURLTTL is how many minutes a temporary URL lasts.
	// FILEABLE_TEMPORARY_URL_TTL sets it.
	TemporaryURLTTL int
	// PublicDisk holds the public collections. FILEABLE_PUBLIC_DISK sets it.
	PublicDisk string
	// PrivateDisk holds the "private." collections. FILEABLE_PRIVATE_DISK
	// sets it.
	PrivateDisk string
	// DefaultMedia is the file served when a collection has no default file,
	// as a path under public/.
	DefaultMedia string
	// FileRouteSecure is the URI of the route that serves private files
	// through the web middleware.
	FileRouteSecure string
	// FileRouteOpen is the URI of the route that serves files that aren't in
	// a secure collection.
	FileRouteOpen string
	// ResponsiveImageRoute is the URI of the route that serves resized images.
	ResponsiveImageRoute string
	// Collections are the collections, by name.
	Collections map[string]Collection
	// ImageSizes are the responsive image sizes, as "width" or
	// "widthxheight", by name.
	ImageSizes map[string]string
}

// DefaultConfig returns the settings of the PHP package's published config.
func DefaultConfig() Config {
	return Config{
		FileNamePattern:      "000000000_000000000",
		TemporaryURLTTL:      30,
		PublicDisk:           "public",
		PrivateDisk:          "local",
		DefaultMedia:         "media/default.png",
		FileRouteSecure:      "/secure/files/{file}",
		FileRouteOpen:        "/open/files/{file}",
		ResponsiveImageRoute: "/images/responsive/{size}/{file}",
		Collections: map[string]Collection{
			"avatar":         {Path: "avatars/", Default: "default.png", Width: 400, Height: 400},
			"banner":         {Path: "media/banners/", Default: "default.png", Width: 1200, Height: 600},
			"default":        {Path: "media/default/", Default: "default.png"},
			"logo":           {Path: "media/logos/", Default: "default.png", Width: 200, Height: 200},
			"private.files":  {Path: "files/"},
			"private.images": {Path: "files/images/", Default: "default.png", Secure: true},
			"private.videos": {Path: "files/videos/", Secure: true},
		},
		ImageSizes: map[string]string{
			"xs":        "431",
			"sm":        "431",
			"md":        "694",
			"lg":        "720",
			"xl":        "1080",
			"xs-square": "431x431",
			"sm-square": "431x431",
			"md-square": "694x694",
			"lg-square": "720x720",
			"xl-square": "1080x1080",
		},
	}
}

// New returns the package. Each configure function changes the settings
// that the package read from the environment.
func New(configure ...func(cfg *Config)) *Media {
	return &Media{configure: configure}
}

// Register installs the package in an application.
func (m *Media) Register(app *laravel.Registrar) error {
	env := app.Env()
	defaults := DefaultConfig()
	cfg := defaults
	cfg.FileNamePattern = env.String("FILEABLE_FILE_NAME_PATTERN", defaults.FileNamePattern)
	cfg.TemporaryURLs = env.Bool("FILEABLE_TEMPORARY_URLS", defaults.TemporaryURLs)
	cfg.TemporaryURLTTL = env.Int("FILEABLE_TEMPORARY_URL_TTL", defaults.TemporaryURLTTL)
	cfg.PublicDisk = env.String("FILEABLE_PUBLIC_DISK", defaults.PublicDisk)
	cfg.PrivateDisk = env.String("FILEABLE_PRIVATE_DISK", defaults.PrivateDisk)

	for _, change := range m.configure {
		change(&cfg)
	}

	m.cfg = cfg
	m.collections = maps.Clone(cfg.Collections)

	app.Services(m)
	app.Web(func(route *routing.Router, _ *config.Config) {
		route.Get(cfg.FileRouteSecure, m.showSecure).Name(SecureFileRoute)
		route.Get(cfg.FileRouteOpen, m.showOpen).Name(OpenFileRoute)
		route.Get(cfg.ResponsiveImageRoute, m.showResponsive).Name(ResponsiveRoute)
	})

	return nil
}

// From returns the Media service that ctx's application installed, the Go
// counterpart of PHP's Media facade. It panics when the application didn't
// install the package.
func From(ctx context.Context) *Media {
	return laravel.ServicesOf[*Media](ctx)
}
