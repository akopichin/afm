package runfile

import (
	"errors"
	"image"
	"io"
	"os"
	"time"

	// Decoders of the formats an image artifact may use.
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
)

const (
	// MaxImageBytes matches the largest pasted attachment.
	MaxImageBytes = 10 << 20
	// Bounds header dimensions against decompression bombs.
	MaxImageDim = 8192
)

var (
	ErrNotImage           = errors.New("not a png, jpeg or gif image")
	ErrDimensionsTooLarge = errors.New("image dimensions are too large")
)

var imageTypes = map[string]string{"png": "image/png", "jpeg": "image/jpeg", "gif": "image/gif"}

// Image reads only the checked bytes: a later append by an agent cannot exceed MaxImageBytes.
type Image struct {
	*io.SectionReader
	Type    string
	ModTime time.Time
	file    *os.File
}

func (img Image) Close() error { return img.file.Close() }

// OpenImage opens rel as Open does and checks it is a png, jpeg or gif within the limits.
func OpenImage(root *os.Root, rel string) (Image, error) {
	f, info, err := Open(root, rel)
	if err != nil {
		return Image{}, err
	}
	img := Image{SectionReader: io.NewSectionReader(f, 0, info.Size()), ModTime: info.ModTime(), file: f}
	if img.Type, err = checkImage(img.SectionReader); err != nil {
		_ = f.Close()
		return Image{}, err
	}
	return img, nil
}

func checkImage(content *io.SectionReader) (string, error) {
	if content.Size() > MaxImageBytes {
		return "", ErrTooLarge
	}
	cfg, format, err := image.DecodeConfig(content)
	mimeType, known := imageTypes[format]
	if err != nil || !known {
		return "", ErrNotImage
	}
	if cfg.Width > MaxImageDim || cfg.Height > MaxImageDim {
		return "", ErrDimensionsTooLarge
	}
	_, err = content.Seek(0, io.SeekStart)
	return mimeType, err
}
