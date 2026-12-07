package runfile

import (
	"errors"
	"image"
	"io"
	"io/fs"
	"os"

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

// OpenImage opens the stage image rel names, as Open does, and checks it is a png, jpeg or gif within MaxImageBytes
// and MaxImageDim. The file is returned at offset 0 with its Content-Type.
func OpenImage(root *os.Root, rel string) (*os.File, fs.FileInfo, string, error) {
	f, info, err := Open(root, rel)
	if err != nil {
		return nil, nil, "", err
	}
	mimeType, err := checkImage(f, info)
	if err != nil {
		_ = f.Close()
		return nil, nil, "", err
	}
	return f, info, mimeType, nil
}

func checkImage(f *os.File, info fs.FileInfo) (string, error) {
	if info.Size() > MaxImageBytes {
		return "", ErrTooLarge
	}
	cfg, format, err := image.DecodeConfig(f)
	mimeType, known := imageTypes[format]
	if err != nil || !known {
		return "", ErrNotImage
	}
	if cfg.Width > MaxImageDim || cfg.Height > MaxImageDim {
		return "", ErrDimensionsTooLarge
	}
	_, err = f.Seek(0, io.SeekStart)
	return mimeType, err
}
