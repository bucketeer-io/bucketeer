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

package api

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc"

	accountclientmock "github.com/bucketeer-io/bucketeer/v2/pkg/account/client/mock"
	"github.com/bucketeer-io/bucketeer/v2/pkg/auth"
	acproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	envproto "github.com/bucketeer-io/bucketeer/v2/proto/environment"
)

func serveBytes(t *testing.T, body []byte) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(body)
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func encodeTestPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 128, A: 255})
		}
	}
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

func TestDownloadAvatar(t *testing.T) {
	t.Parallel()
	patterns := []struct {
		desc      string
		size      int
		expectErr bool
	}{
		{desc: "at the limit", size: maxAvatarDownloadBytes},
		{desc: "one byte over the limit", size: maxAvatarDownloadBytes + 1, expectErr: true},
		{desc: "well over the limit", size: 3 * maxAvatarDownloadBytes, expectErr: true},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			s := newAuthTypeTestService(t, nil)
			data, err := s.downloadAvatar(context.Background(), serveBytes(t, make([]byte, p.size)))
			if p.expectErr {
				assert.Error(t, err)
				assert.Nil(t, data)
				return
			}
			require.NoError(t, err)
			assert.Len(t, data, p.size)
		})
	}
}

func TestUpdateUserInfoForOrganizationsAvatar(t *testing.T) {
	t.Parallel()
	smallPNG := encodeTestPNG(t, 96, 96)
	patterns := []struct {
		desc   string
		avatar []byte
		check  func(*testing.T, *acproto.UpdateAccountV2Request_AccountV2Avatar)
	}{
		{
			desc:   "a large picture is downscaled to a JPEG",
			avatar: encodeTestPNG(t, 1024, 1024),
			check: func(t *testing.T, avatar *acproto.UpdateAccountV2Request_AccountV2Avatar) {
				require.NotNil(t, avatar)
				assert.Equal(t, "image/jpeg", avatar.AvatarFileType)
				cfg, err := jpeg.DecodeConfig(bytes.NewReader(avatar.AvatarImage))
				require.NoError(t, err)
				assert.Equal(t, 256, cfg.Width)
				assert.Equal(t, 256, cfg.Height)
			},
		},
		{
			desc:   "a small picture is kept with its own file type",
			avatar: smallPNG,
			check: func(t *testing.T, avatar *acproto.UpdateAccountV2Request_AccountV2Avatar) {
				require.NotNil(t, avatar)
				assert.Equal(t, "image/png", avatar.AvatarFileType)
				assert.Equal(t, smallPNG, avatar.AvatarImage)
			},
		},
		{
			desc:   "a picture that cannot be decoded is skipped",
			avatar: []byte("not an image"),
			check: func(t *testing.T, avatar *acproto.UpdateAccountV2Request_AccountV2Avatar) {
				assert.Nil(t, avatar)
			},
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			mockController := gomock.NewController(t)
			s := newAuthTypeTestService(t, nil)
			accountClient := accountclientmock.NewMockClient(mockController)
			s.accountClient = accountClient
			accountClient.EXPECT().GetAccountV2(gomock.Any(), gomock.Any()).Return(
				&acproto.GetAccountV2Response{
					Account: &acproto.AccountV2{Email: "user@example.com", OrganizationId: "org-1"},
				}, nil)
			var req *acproto.UpdateAccountV2Request
			accountClient.EXPECT().UpdateAccountV2(gomock.Any(), gomock.Any()).DoAndReturn(
				func(_ context.Context, r *acproto.UpdateAccountV2Request, _ ...grpc.CallOption) (
					*acproto.UpdateAccountV2Response, error,
				) {
					req = r
					return &acproto.UpdateAccountV2Response{}, nil
				})

			s.updateUserInfoForOrganizations(context.Background(), &auth.UserInfo{
				Email:     "user@example.com",
				FirstName: "First",
				LastName:  "Last",
				Avatar:    serveBytes(t, p.avatar),
			}, []*envproto.Organization{{Id: "org-1"}})

			require.NotNil(t, req)
			assert.Equal(t, "First", req.FirstName.GetValue())
			assert.Equal(t, "Last", req.LastName.GetValue())
			p.check(t, req.Avatar)
		})
	}
}
