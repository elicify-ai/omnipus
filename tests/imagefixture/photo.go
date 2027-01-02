//go:build s1seams

package imagefixture

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"testing"

	"github.com/stretchr/testify/require"
)

// TelegramPhoto is a real synthetic JPEG, not a PNG with a JPEG filename.
func TelegramPhoto(t *testing.T) []byte {
	t.Helper()
	pixels := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			pixels.SetRGBA(x, y, color.RGBA{R: uint8(x * 13), G: uint8(y * 11), B: 31, A: 255})
		}
	}
	var b bytes.Buffer
	require.NoError(t, jpeg.Encode(&b, pixels, nil))
	return b.Bytes()
}
