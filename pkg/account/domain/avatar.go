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
	_ "image/gif" // register the GIF decoder
	"image/jpeg"
	_ "image/png" // register the PNG decoder

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // register the WebP decoder

	pkgErr "github.com/bucketeer-io/bucketeer/v2/pkg/error"
)

const (
	// Avatars are shown at 128px or smaller, so 256px keeps them sharp on high-DPI screens.
	// The console's crop step uses the same size and quality.
	maxAvatarDimension = 256
	avatarJPEGQuality  = 90
	// Decoding allocates about 4 bytes per pixel, so larger images are refused before decoding.
	maxAvatarSourcePixels = 4096 * 4096
)

var (
	ErrAvatarImageInvalid = pkgErr.NewErrorInvalidArgNotMatchFormat(
		pkgErr.AccountPackageName, "avatar image cannot be decoded", "avatar_image")
	ErrAvatarImageTooLarge = pkgErr.NewErrorExceededMax(
		pkgErr.AccountPackageName, "avatar image is too large", "avatar_image", MaxAvatarImageBytes)
)

// DownscaleAvatar returns the avatar and its MIME type. An avatar within
// 256x256 and MaxAvatarImageBytes is returned as it is. A larger one is scaled
// down to fit 256x256 and re-encoded as a JPEG.
func DownscaleAvatar(data []byte) ([]byte, string, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, "", ErrAvatarImageInvalid
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width*cfg.Height > maxAvatarSourcePixels {
		return nil, "", ErrAvatarImageInvalid
	}
	// The header alone does not prove the pixel data is complete, so decode before keeping the original.
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, "", ErrAvatarImageInvalid
	}
	if cfg.Width <= maxAvatarDimension && cfg.Height <= maxAvatarDimension && len(data) <= MaxAvatarImageBytes {
		return data, "image/" + format, nil
	}
	width, height := fitAvatarWithin(src.Bounds().Dx(), src.Bounds().Dy(), maxAvatarDimension)
	dst := image.NewRGBA(image.Rect(0, 0, width, height))
	// JPEG has no alpha channel, so transparent areas are drawn on white instead of black.
	draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Over, nil)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: avatarJPEGQuality}); err != nil {
		return nil, "", err
	}
	if buf.Len() > MaxAvatarImageBytes {
		return nil, "", ErrAvatarImageTooLarge
	}
	return buf.Bytes(), "image/jpeg", nil
}

// fitAvatarWithin returns the size that fits width x height within maxSize,
// keeping the aspect ratio. Images already within maxSize are not enlarged.
func fitAvatarWithin(width, height, maxSize int) (int, int) {
	if width <= maxSize && height <= maxSize {
		return width, height
	}
	if width >= height {
		return maxSize, max(1, height*maxSize/width)
	}
	return max(1, width*maxSize/height), maxSize
}
