package util

import (
	"errors"
	"image"
	"image/png"
	"io"

	"github.com/disintegration/imaging"
)

// maxPixels limits the memory for decoding an image. Compressed files of a few kilobytes
// can otherwise take gigabytes. Photos of current phones have up to 50 megapixels.
const maxPixels = 64_000_000

var ErrImageTooLarge = errors.New("image has too many pixels")

func ResizeImage(file io.ReadSeeker, maxDimension int) (image.Image, error) {
	config, _, err := image.DecodeConfig(file)
	if err != nil {
		return nil, err
	}
	if int64(config.Width)*int64(config.Height) > maxPixels {
		return nil, ErrImageTooLarge
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}

	img, err := imaging.Decode(file, imaging.AutoOrientation(true))
	if err != nil {
		return img, err
	}
	if img.Bounds().Dx() > maxDimension {
		img = imaging.Resize(img, maxDimension, 0, imaging.Linear)
	}
	if img.Bounds().Dy() > maxDimension {
		img = imaging.Resize(img, 0, maxDimension, imaging.Linear)
	}

	return img, nil
}

func SaveImage(img image.Image, path string) error {
	opts := []imaging.EncodeOption{
		imaging.JPEGQuality(60),
		imaging.PNGCompressionLevel(png.BestCompression),
	}

	return imaging.Save(img, path, opts...)
}
