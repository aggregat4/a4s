package imaging

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// picture is a w × h image, opaque or with a transparent corner.
func picture(w, h int, transparent bool) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: 120, A: 255})
		}
	}
	if transparent {
		img.Set(0, 0, color.NRGBA{})
	}
	return img
}

func encodePNG(t *testing.T, img image.Image) []byte {
	var b bytes.Buffer
	require.NoError(t, png.Encode(&b, img))
	return b.Bytes()
}

func TestPhotographsBecomeJPEGsWithinTheLongestSide(t *testing.T) {
	var b bytes.Buffer
	require.NoError(t, jpeg.Encode(&b, picture(400, 200, false), nil))
	both, err := Process(b.Bytes(), Limits{MaxBytes: 1 << 20, MaxPixels: 1_000_000, MaxSide: 100, SmallSide: 40, ThumbSide: 30})
	require.NoError(t, err)
	assert.Equal(t, 40, both.Small.Width)
	assert.Equal(t, 20, both.Small.Height)
	assert.Equal(t, 60, both.Thumb.Width, "a thumbnail's shorter side is at most ThumbSide")
	assert.Equal(t, 30, both.Thumb.Height)
	out := both.Full
	assert.Equal(t, "image/jpeg", out.MediaType)
	assert.Equal(t, 100, out.Width)
	assert.Equal(t, 50, out.Height)
	assert.Len(t, out.SHA256, 64)
	decoded, err := jpeg.Decode(bytes.NewReader(out.Data))
	require.NoError(t, err)
	assert.Equal(t, image.Rect(0, 0, 100, 50), decoded.Bounds())
}

func TestOpaquePNGsBecomeJPEGsAndTransparentOnesStayPNGs(t *testing.T) {
	out, err := Process(encodePNG(t, picture(60, 40, false)), DefaultLimits)
	require.NoError(t, err)
	assert.Equal(t, "image/jpeg", out.Full.MediaType)
	assert.Equal(t, 60, out.Full.Width)
	assert.Equal(t, 60, out.Small.Width, "small images are not enlarged")
	assert.Equal(t, 60, out.Thumb.Width)

	out, err = Process(encodePNG(t, picture(60, 40, true)), DefaultLimits)
	require.NoError(t, err)
	assert.Equal(t, "image/png", out.Full.MediaType)
}

func TestWhatIsNoImageIsRefused(t *testing.T) {
	for name, data := range map[string][]byte{
		"svg":  []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`),
		"html": []byte(`<!doctype html><title>x</title>`),
		"text": []byte("just text"),
	} {
		_, err := Process(data, DefaultLimits)
		assert.ErrorIs(t, err, ErrNotAnImage, name)
	}
	// A PNG cut short is refused too.
	data := encodePNG(t, picture(60, 40, false))
	_, err := Process(data[:len(data)/2], DefaultLimits)
	assert.Error(t, err)
}

func TestImagesBeyondTheLimitsAreRefusedBeforeDecoding(t *testing.T) {
	data := encodePNG(t, picture(300, 300, false))
	_, err := Process(data, Limits{MaxBytes: 1 << 20, MaxPixels: 300*300 - 1, MaxSide: 2000, SmallSide: 640})
	assert.ErrorContains(t, err, "300 × 300 pixels")
	_, err = Process(data, Limits{MaxBytes: 10, MaxPixels: 1 << 30, MaxSide: 2000, SmallSide: 640})
	assert.ErrorContains(t, err, "larger than")
}
