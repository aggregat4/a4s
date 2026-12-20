// Package imaging turns untrusted image bytes into an image the portal can
// serve: it accepts JPEG, PNG, GIF and WebP, refuses images too large to
// decode safely, scales the longest side down to a limit, and encodes the
// result afresh. Encoding afresh drops metadata, such as a camera's GPS
// position, and anything that is not the picture.
package imaging

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"net/http"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/webp"
)

// Limits bound what is accepted and what is kept.
type Limits struct {
	// MaxBytes bounds the bytes read.
	MaxBytes int64
	// MaxPixels bounds width × height before decoding, so that a small
	// file cannot claim a huge picture.
	MaxPixels int
	// MaxSide is the longest side kept; larger images are scaled down.
	MaxSide int
	// SmallSide is the longest side of the small copy shown in galleries.
	SmallSide int
	// ThumbSide is the shorter side of the thumbnail shown in lists, which
	// may crop it to any shape.
	ThumbSide int
}

// DefaultLimits suit photographs of buildings.
var DefaultLimits = Limits{MaxBytes: 20 << 20, MaxPixels: 60_000_000, MaxSide: 2000, SmallSide: 640, ThumbSide: 160}

// Processed is an image in the three sizes the portal serves.
type Processed struct {
	Full  Image
	Small Image
	Thumb Image
}

// Image is an image ready to be stored and served.
type Image struct {
	Data      []byte
	MediaType string
	Width     int
	Height    int
	SHA256    string
}

// ErrNotAnImage is returned for bytes that are no image the portal takes.
var ErrNotAnImage = errors.New("this is not a JPEG, PNG, GIF or WebP image")

// Process checks data, and scales and encodes it afresh in every size.
func Process(data []byte, limits Limits) (Processed, error) {
	picture, err := decodeChecked(data, limits)
	if err != nil {
		return Processed{}, err
	}
	full, err := encode(scale(picture, limits.MaxSide))
	if err != nil {
		return Processed{}, err
	}
	small, err := encode(scale(picture, limits.SmallSide))
	if err != nil {
		return Processed{}, err
	}
	thumb, err := encode(scaleShorter(picture, limits.ThumbSide))
	if err != nil {
		return Processed{}, err
	}
	return Processed{Full: full, Small: small, Thumb: thumb}, nil
}

// decodeChecked decodes data once it is known to be an image within the
// limits.
func decodeChecked(data []byte, limits Limits) (image.Image, error) {
	if int64(len(data)) > limits.MaxBytes {
		return nil, fmt.Errorf("the image is larger than %d MB", limits.MaxBytes>>20)
	}
	kind := http.DetectContentType(data)
	var decodeConfig func([]byte) (image.Config, error)
	var decode func([]byte) (image.Image, error)
	switch kind {
	case "image/jpeg":
		decodeConfig = func(b []byte) (image.Config, error) { return jpeg.DecodeConfig(bytes.NewReader(b)) }
		decode = func(b []byte) (image.Image, error) { return jpeg.Decode(bytes.NewReader(b)) }
	case "image/png":
		decodeConfig = func(b []byte) (image.Config, error) { return png.DecodeConfig(bytes.NewReader(b)) }
		decode = func(b []byte) (image.Image, error) { return png.Decode(bytes.NewReader(b)) }
	case "image/gif":
		// The first frame: the portal shows pictures, not animations.
		decodeConfig = func(b []byte) (image.Config, error) { return gif.DecodeConfig(bytes.NewReader(b)) }
		decode = func(b []byte) (image.Image, error) { return gif.Decode(bytes.NewReader(b)) }
	case "image/webp":
		decodeConfig = func(b []byte) (image.Config, error) { return webp.DecodeConfig(bytes.NewReader(b)) }
		decode = func(b []byte) (image.Image, error) { return webp.Decode(bytes.NewReader(b)) }
	default:
		return nil, ErrNotAnImage
	}
	config, err := decodeConfig(data)
	if err != nil {
		return nil, fmt.Errorf("reading the image: %w", err)
	}
	if config.Width <= 0 || config.Height <= 0 || config.Width*config.Height > limits.MaxPixels {
		return nil, fmt.Errorf("the image is %d × %d pixels, more than the portal takes", config.Width, config.Height)
	}
	picture, err := decode(data)
	if err != nil {
		return nil, fmt.Errorf("reading the image: %w", err)
	}
	return picture, nil
}

// encode writes a picture as a JPEG, or as a PNG when it has transparent
// pixels.
func encode(picture image.Image) (Image, error) {
	var out bytes.Buffer
	var err error
	mediaType := "image/jpeg"
	if opaque(picture) {
		err = jpeg.Encode(&out, flatten(picture), &jpeg.Options{Quality: 85})
	} else {
		mediaType = "image/png"
		err = (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&out, picture)
	}
	if err != nil {
		return Image{}, fmt.Errorf("encoding the image: %w", err)
	}
	bounds := picture.Bounds()
	sum := sha256.Sum256(out.Bytes())
	return Image{
		Data:      out.Bytes(),
		MediaType: mediaType,
		Width:     bounds.Dx(),
		Height:    bounds.Dy(),
		SHA256:    hex.EncodeToString(sum[:]),
	}, nil
}

// scale shrinks a picture so that its longest side is at most maxSide.
func scale(picture image.Image, maxSide int) image.Image {
	w, h := picture.Bounds().Dx(), picture.Bounds().Dy()
	return shrink(picture, maxSide, max(w, h))
}

// scaleShorter shrinks a picture so that its shorter side is at most side.
func scaleShorter(picture image.Image, side int) image.Image {
	w, h := picture.Bounds().Dx(), picture.Bounds().Dy()
	return shrink(picture, side, min(w, h))
}

// shrink scales a picture by side / from, when that makes it smaller.
func shrink(picture image.Image, side, from int) image.Image {
	if from <= side {
		return picture
	}
	bounds := picture.Bounds()
	// Rounded to the nearest pixel: 900 × 600 at 640 is 640 × 427.
	w := max(1, (2*bounds.Dx()*side+from)/(2*from))
	h := max(1, (2*bounds.Dy()*side+from)/(2*from))
	scaled := image.NewRGBA(image.Rect(0, 0, w, h))
	xdraw.CatmullRom.Scale(scaled, scaled.Bounds(), picture, bounds, xdraw.Src, nil)
	return scaled
}

// opaque tells whether a picture has no transparent pixels, so that it can
// be a JPEG.
func opaque(picture image.Image) bool {
	if o, ok := picture.(interface{ Opaque() bool }); ok {
		return o.Opaque()
	}
	return true
}

// flatten gives JPEG an RGBA picture, whatever the source's color model.
func flatten(picture image.Image) image.Image {
	switch picture.(type) {
	case *image.YCbCr, *image.Gray, *image.RGBA:
		return picture
	}
	bounds := picture.Bounds()
	rgba := image.NewRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	draw.Draw(rgba, rgba.Bounds(), picture, bounds.Min, draw.Src)
	return rgba
}
