package fileable

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"

	"go.laravel.com/storage"
	"go.laravel.com/web"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// saveCropped crops an uploaded image to the collection's size and stores it.
// Formats that can't be encoded again, such as WebP, are stored as they are.
func (m *Media) saveCropped(ctx context.Context, res resolved, disk *storage.Disk, file *web.Upload, name string) error {
	contents, err := os.ReadFile(file.Path())
	if err != nil {
		return err
	}

	cropped, err := cover(contents, file.ContentType(), res.collection.Width, res.collection.Height)
	if err != nil {
		cropped = contents
	}

	return disk.Put(ctx, join(res.collection.Path, name), cropped)
}

// cover scales an image to fill width by height and crops the overflow from
// the centre, keeping its format.
func cover(contents []byte, mime string, width, height int) ([]byte, error) {
	source, _, err := image.Decode(bytes.NewReader(contents))
	if err != nil {
		return nil, err
	}

	bounds := source.Bounds()
	scale := max(float64(width)/float64(bounds.Dx()), float64(height)/float64(bounds.Dy()))
	cropWidth, cropHeight := int(float64(width)/scale), int(float64(height)/scale)
	left := bounds.Min.X + (bounds.Dx()-cropWidth)/2
	top := bounds.Min.Y + (bounds.Dy()-cropHeight)/2
	crop := image.Rect(left, top, left+cropWidth, top+cropHeight)

	target := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.CatmullRom.Scale(target, target.Bounds(), source, crop, draw.Src, nil)

	var out bytes.Buffer

	switch mime {
	case "image/jpeg":
		err = jpeg.Encode(&out, target, &jpeg.Options{Quality: 90})
	case "image/png":
		err = png.Encode(&out, target)
	case "image/gif":
		err = gif.Encode(&out, target, nil)
	default:
		return nil, fmt.Errorf("fileable: can't encode %s images", mime)
	}

	return out.Bytes(), err
}
