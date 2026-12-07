package runfile

import (
	"errors"
	"image"
	"io"
	"os"
	"time"

	// Blank imports register the decoders whose formats an image artifact may use.
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
)

const (
	// MaxImageBytes matches the largest pasted attachment: a larger stage image is refused rather than served.
	MaxImageBytes = 10 << 20
	// MaxImageDim bounds the width and height in the image header, a cheap guard against decompression bombs.
	MaxImageDim = 8192
)

var (
	ErrNotImage           = errors.New("not a png, jpeg or gif image")
	ErrDimensionsTooLarge = errors.New("image dimensions are too large")
)

var imageTypes = map[string]string{"png": "image/png", "jpeg": "image/jpeg", "gif": "image/gif"}

// Image is a stage image that passed OpenImage's checks. It reads only the checked bytes: an agent appending to
// the file afterwards cannot push what is served past MaxImageBytes.
type Image struct {
	*io.SectionReader
	Type    string
	ModTime time.Time
	file    *os.File
}

func (img Image) Close() error { return img.file.Close() }

// OpenImage opens the stage image rel names, as Open does, and checks it is a png, jpeg or gif within MaxImageBytes
// and MaxImageDim.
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
