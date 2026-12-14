// Copyright 2026 The Bucketeer Authors.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package domain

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

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

func TestDownscaleAvatar(t *testing.T) {
	t.Parallel()

	t.Run("returns a small avatar as it is", func(t *testing.T) {
		t.Parallel()
		data := encodePNG(t, image.NewRGBA(image.Rect(0, 0, 96, 96)))
		out, fileType, err := DownscaleAvatar(data)
		require.NoError(t, err)
		assert.Equal(t, data, out)
		assert.Equal(t, "image/png", fileType)
	})

	t.Run("scales a large avatar down to a JPEG keeping the aspect ratio", func(t *testing.T) {
		t.Parallel()
		src := image.NewRGBA(image.Rect(0, 0, 1024, 512))
		for y := 0; y < 512; y++ {
			for x := 0; x < 1024; x++ {
				src.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 128, A: 255})
			}
		}
		out, fileType, err := DownscaleAvatar(encodePNG(t, src))
		require.NoError(t, err)
		assert.Equal(t, "image/jpeg", fileType)
		assert.LessOrEqual(t, len(out), MaxAvatarImageBytes)
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(out))
		require.NoError(t, err)
		assert.Equal(t, 256, cfg.Width)
		assert.Equal(t, 128, cfg.Height)
	})

	t.Run("draws transparent areas on white", func(t *testing.T) {
		t.Parallel()
		out, _, err := DownscaleAvatar(encodePNG(t, image.NewNRGBA(image.Rect(0, 0, 512, 512))))
		require.NoError(t, err)
		img, err := jpeg.Decode(bytes.NewReader(out))
		require.NoError(t, err)
		r, g, b, _ := img.At(128, 128).RGBA()
		assert.Greater(t, r>>8, uint32(240))
		assert.Greater(t, g>>8, uint32(240))
		assert.Greater(t, b>>8, uint32(240))
	})

	t.Run("refuses data that is not an image", func(t *testing.T) {
		t.Parallel()
		_, _, err := DownscaleAvatar([]byte("not an image"))
		assert.ErrorIs(t, err, ErrAvatarImageInvalid)
	})

	t.Run("refuses a small image whose pixel data is truncated", func(t *testing.T) {
		t.Parallel()
		data := encodePNG(t, image.NewRGBA(image.Rect(0, 0, 96, 96)))
		// The PNG signature and IHDR chunk only: a valid 96x96 header with no image data.
		truncated := data[:33]
		_, err := png.DecodeConfig(bytes.NewReader(truncated))
		require.NoError(t, err, "the header alone must still look valid")
		_, _, err = DownscaleAvatar(truncated)
		assert.ErrorIs(t, err, ErrAvatarImageInvalid)
	})

	t.Run("refuses an image too large to decode safely", func(t *testing.T) {
		t.Parallel()
		// A GIF header declaring a 65535x65535 image, with no pixel data.
		header := []byte("GIF89a\xff\xff\xff\xff\x00\x00\x00")
		_, _, err := DownscaleAvatar(header)
		assert.ErrorIs(t, err, ErrAvatarImageInvalid)
	})
}

func TestFitAvatarWithin(t *testing.T) {
	t.Parallel()
	patterns := []struct {
		width, height, expectedWidth, expectedHeight int
	}{
		{3024, 3024, 256, 256},
		{1000, 500, 256, 128},
		{500, 1000, 128, 256},
		{120, 80, 120, 80},
		{10000, 1, 256, 1},
	}
	for _, p := range patterns {
		width, height := fitAvatarWithin(p.width, p.height, 256)
		assert.Equal(t, p.expectedWidth, width, "%dx%d", p.width, p.height)
		assert.Equal(t, p.expectedHeight, height, "%dx%d", p.width, p.height)
	}
}
