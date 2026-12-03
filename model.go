package fileable

import (
	"context"
	"errors"
	"path"
	"strings"
)

// FileField is a model column that holds a file name, and the collection the
// file is saved in.
type FileField struct {
	// Field is the field's name, such as the request field the file comes
	// from.
	Field string
	// Collection is the collection the file is saved in.
	Collection string
	// Value is the stored file name.
	Value string
}

// Fileable is a model with files, the counterpart of PHP's Fileable trait.
// FileFields lists the model's file columns, and the first is its main file:
//
//	func (u *User) FileFields() []fileable.FileField {
//		return []fileable.FileField{{Field: "image", Collection: "avatar", Value: u.Avatar}}
//	}
//
// Pass the model to [Files], [MediaFile], [MediaFileInfo], [GetFiles],
// [DefaultImage], [ResponsiveImages] and [RemoveFiles]. Save uploads with
// [Media.Save] and store the returned name on the model. To delete the files
// with the model, call [RemoveFiles] from its Deleting hook.
type Fileable interface {
	FileFields() []FileField
}

// LegacyFileable is a [Fileable] model whose stored values may include a
// directory, for files saved before the collection existed.
type LegacyFileable interface {
	Fileable
	LegacyMode() bool
}

// ErrNoFileFields matches the error for a model without file fields.
var ErrNoFileFields = errors.New("fileable: the model has no file fields")

// Files returns the URL of every file of a model, by field.
func Files(ctx context.Context, model Fileable) (map[string]string, error) {
	files := map[string]string{}

	for _, field := range model.FileFields() {
		link, err := retrieve(ctx, model, field)
		if err != nil {
			return nil, err
		}

		files[field.Field] = link
	}

	return files, nil
}

// MediaFile returns the URL of a model's main file.
func MediaFile(ctx context.Context, model Fileable) (string, error) {
	field, err := mainField(model)
	if err != nil {
		return "", err
	}

	return retrieve(ctx, model, field)
}

// MediaFileInfo returns the details of a model's main file, keyed by its
// field.
func MediaFileInfo(ctx context.Context, model Fileable) (map[string]MediaInfo, error) {
	field, err := mainField(model)
	if err != nil {
		return nil, err
	}

	info, err := From(ctx).MediaInfo(ctx, field.Collection, field.Value)
	if err != nil {
		return nil, err
	}

	return map[string]MediaInfo{field.Field: info}, nil
}

// GetFiles returns the details of every file of a model, by field.
func GetFiles(ctx context.Context, model Fileable) (map[string]MediaInfo, error) {
	files := map[string]MediaInfo{}

	for _, field := range model.FileFields() {
		info, err := From(ctx).MediaInfo(ctx, field.Collection, field.Value)
		if err != nil {
			return nil, err
		}

		files[field.Field] = info
	}

	return files, nil
}

// DefaultImage returns the URL of the default file of a model's main
// collection.
func DefaultImage(ctx context.Context, model Fileable) (string, error) {
	field, err := mainField(model)
	if err != nil {
		return "", err
	}

	return From(ctx).DefaultMedia(ctx, field.Collection)
}

// ResponsiveImages returns a URL for each responsive image size, by field.
// Files that aren't images give the default image for every size.
func ResponsiveImages(ctx context.Context, model Fileable) (map[string]map[string]string, error) {
	media := From(ctx)
	images := map[string]map[string]string{}

	for _, field := range model.FileFields() {
		filePath, err := media.GetPath(ctx, field.Collection, field.Value)
		if err != nil {
			return nil, err
		}

		def, err := media.DefaultMedia(ctx, field.Collection)
		if err != nil {
			return nil, err
		}

		isImage := strings.HasPrefix(mimeFromName(filePath), "image/") && !isURL(field.Value)
		sizes := map[string]string{}

		for size := range media.cfg.ImageSizes {
			if !isImage {
				sizes[size] = def

				continue
			}

			link, err := urlsRoute(ctx, size, path.Base(filePath))
			if err != nil {
				return nil, err
			}

			sizes[size] = link
		}

		images[field.Field] = sizes
	}

	return images, nil
}

// RemoveFiles deletes every file of a model, keeping default files.
func RemoveFiles(ctx context.Context, model Fileable) error {
	for _, field := range model.FileFields() {
		if _, err := From(ctx).Delete(ctx, field.Collection, field.Value); err != nil {
			return err
		}
	}

	return nil
}

func mainField(model Fileable) (FileField, error) {
	fields := model.FileFields()
	if len(fields) == 0 {
		return FileField{}, ErrNoFileFields
	}

	return fields[0], nil
}

func retrieve(ctx context.Context, model Fileable, field FileField) (string, error) {
	if legacy, ok := model.(LegacyFileable); ok && legacy.LegacyMode() {
		return From(ctx).GetMediaLegacy(ctx, field.Collection, field.Value)
	}

	return From(ctx).GetMedia(ctx, field.Collection, field.Value)
}
