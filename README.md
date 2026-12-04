# Laravel Fileable for Go

A [Laravel Go](https://laravel.com/go) package that saves, serves and resizes the files of your models. It's the Go port of [toneflix/laravel-fileable](https://github.com/toneflix/laravel-fileable), with the same collections, file name patterns, file routes and responsive images.

## Requirements

- Go 1.27 or newer
- `go.laravel.com` v0.2

## Installation

```shell
go get github.com/toneflix/laravel-fileable-go
```

Add the package to `bootstrap/app.go`:

```go
import fileable "github.com/toneflix/laravel-fileable-go"

func Options() laravel.Options {
	return laravel.Options{
		Packages: []laravel.Package{fileable.New()},
	}
}
```

## Configuration

The defaults match PHP's `config/toneflix-fileable.php`: the `avatar`, `banner`, `default` and `logo` collections, the `private.files`, `private.images` and `private.videos` collections, and the `xs` to `xl-square` image sizes. These environment variables change the common settings:

```dotenv
FILEABLE_FILE_NAME_PATTERN=000000000_000000000
FILEABLE_TEMPORARY_URLS=false
FILEABLE_TEMPORARY_URL_TTL=30
FILEABLE_PUBLIC_DISK=public
FILEABLE_PRIVATE_DISK=local
```

Change anything else with a function passed to `New`:

```go
fileable.New(func(cfg *fileable.Config) {
	cfg.Collections["documents"] = fileable.Collection{Path: "documents/", Default: "default.png"}
	cfg.Collections["private.contracts"] = fileable.Collection{Path: "contracts/", Secure: true}
})
```

A `Collection` takes a `Path`, and optionally a `Default` file (a name in the collection or a full URL), a `Width` and `Height` that saved images are cropped to, `Secure` for private collections and a `Disk`. Another package may add collections at runtime with `fileable.From(ctx).AddCollection(..)`.

Public collections live on the `public` disk, which Laravel serves at `/storage`, and collections named `private.*` live on the `local` disk. A collection's own `Disk` wins over both.

## Usage

`fileable.From(ctx)` returns the `*fileable.Media` service. It's the counterpart of PHP's `Media` and `Fileable` facades, and a `*web.Request` works as the context.

```go
type UpdateAvatar struct {
	Avatar *web.Upload `json:"avatar"`
}

func (f *UpdateAvatar) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Avatar, rule.Required, rule.Image))
}

func Update(r *web.Request) *web.Response {
	form, err := r.Validate[UpdateAvatar]()
	if err != nil {
		return web.Fail(err)
	}

	saved, err := fileable.From(r).Save(r, "avatar", form.Avatar, "old-name.png")
	if err != nil {
		return web.Fail(err)
	}

	link, err := fileable.From(r).GetMedia(r, "avatar", saved.NewName)
	if err != nil {
		return web.Fail(err)
	}

	return web.Text(link)
}
```

| PHP | Go |
| --- | --- |
| `save($type, $file, $old)` | `Save(ctx, collection, *web.Upload, old)`, returns `Saved{NewName, OriginalName}` |
| `saveEncoded($type, $data, $old)` | `SaveEncoded(ctx, collection, data, old)` |
| `getMedia($type, $src)` | `GetMedia(ctx, collection, src)` |
| `getMedia($type, $src, legacyMode: true)` | `GetMediaLegacy(ctx, collection, src)` |
| `getPath`, `exists`, `delete` | `GetPath`, `Exists`, `Delete` |
| `getDefaultMedia($type)` | `DefaultMedia(ctx, collection)` |
| `mediaInfo($type, $src)` | `MediaInfo(ctx, collection, src)`, returns `fileable.MediaInfo` |
| `dynamicFile($file)` / `resizeResponse($file, $size)` | `DynamicFile(r, file, secure)` / `ResizeResponse(r, file, size)` |
| `Initiator::generateStringFromPattern` | `fileable.GenerateStringFromPattern` |
| `Initiator::base64urlEncode` / `base64urlDecode` | `fileable.Base64URLEncode` / `Base64URLDecode` |
| `Events\FileSaved` | `fileable.FileSaved` |

`MediaInfo` encodes to JSON with PHP's keys: `url`, `ext`, `type`, `mime`, `size`, `path`, `isImage`, `dynamicLink` and `secureLink`. An empty `src` stands for PHP's `null`.

### Models

Implement `fileable.Fileable` on a model to list its file columns. The first field is the model's main file. Add a `LegacyMode() bool` method for files saved with their directory.

```go
func (u *User) FileFields() []fileable.FileField {
	return []fileable.FileField{
		{Field: "image", Collection: "avatar", Value: u.Avatar},
		{Field: "video", Collection: "default", Value: u.Video},
	}
}

link, err := fileable.MediaFile(r, &user)
links, err := fileable.Files(r, &user)
details, err := fileable.GetFiles(r, &user)
sizes, err := fileable.ResponsiveImages(r, &user)
```

`MediaFileInfo`, `DefaultImage` and `RemoveFiles` work the same way. Call `RemoveFiles` from the model's `Deleting` hook to delete its files with it.

### Routes

The package adds three `web` routes, with the PHP package's route names. Their URIs are in `Config`:

| Route | Name | Serves |
| --- | --- | --- |
| `GET /secure/files/{file}` | `fileable.secure.file` | A file from any collection. `{file}` is the Base64URL encoded path. |
| `GET /open/files/{file}` | `fileable.open.file` | A file from a collection that isn't `Secure`. |
| `GET /images/responsive/{size}/{file}` | `imagecache` | An image from a public collection, cropped to a size from `ImageSizes`. |

Remote disks, such as S3, redirect to a temporary URL. To protect the secure route, add middleware for its path in your application.

## Differences from the PHP package

- Files are saved by explicit calls to `Media`. Go models can't read the request, so saving a model doesn't save its uploads and deleting it doesn't delete its files. Call `Save` in your handler and `RemoveFiles` in the model's hook.
- The model helpers are package functions that take the model, since Go has no traits.
- Disk paths have no `public/` prefix. Public collections use the `public` disk and private ones the `local` disk, instead of folders on one disk, so the `symlinks` setting and `storage:link` aren't needed.
- `FileSaved` carries the collection, `MediaInfo` and original file name, not the model.
- Files are served with Laravel's disk responses, which handle `HEAD` and byte ranges, so the `Streamer` class and `streamable_mimes` setting are gone.
- The open route refuses files in `Secure` collections, and both routes only serve files inside a collection's directory. The PHP routes served any path on the disk.
- The responsive route is `/images/responsive/{size}/{file}`. `{size}` is a name from `ImageSizes` (as `ResponsiveImages` links) or a `width` or `widthxheight` value (as PHP's links did). Unknown sizes use `md`. Images are found by checking each public collection's directory instead of scanning the symlinked folders, and aren't cached.
- JPEG, PNG and GIF images are cropped. WebP images are read but saved and served uncropped, because Go's standard library can't encode WebP.
- The collection `visibility`, `decode_remote_files` (never implemented in PHP) and `file_route_secure_middleware` settings are gone.
- `RemoveFiles` deletes every field's file. PHP's `removeFile` stopped after the first.
- Unknown collections return an error matching `fileable.ErrUnknownCollection`. Absolute URLs in `GetMedia` are returned as they are, without PHP's `localhost` port rewriting.

## Testing

```shell
go test ./...
```

The tests fake the disks with `laraveltest.FakeDisk`.

## License

MIT. See [LICENSE.md](LICENSE.md).
