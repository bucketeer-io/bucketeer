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
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/encoding/protojson"

	v2asmock "github.com/bucketeer-io/bucketeer/v2/pkg/account/storage/v2/mock"
	v2alsmock "github.com/bucketeer-io/bucketeer/v2/pkg/auditlog/storage/v2/mock"
	"github.com/bucketeer-io/bucketeer/v2/pkg/rpc"
	"github.com/bucketeer-io/bucketeer/v2/pkg/rpc/gateway"
	"github.com/bucketeer-io/bucketeer/v2/pkg/token"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	proto "github.com/bucketeer-io/bucketeer/v2/proto/auditlog"
	domaineventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/domain"
)

// TestListAuditLogsThroughGateway lists a page of audit logs whose editors have
// large avatars through the REST gateway, as the web console does.
func TestListAuditLogsThroughGateway(t *testing.T) {
	t.Parallel()
	// Does not use maxListAvatarBytes, so the test also builds against code without the budget.
	const (
		rows           = 50 // page size the web console requests
		avatarBytes    = 150 * 1024
		avatarBudget   = 1024 * 1024 // maxListAvatarBytes
		grpcLimitBytes = 4 * 1024 * 1024
	)
	require.Greater(t, rows*avatarBytes, grpcLimitBytes, "one avatar per row must go over the gRPC limit")
	patterns := []struct {
		desc                string
		editors             int // rows are spread over this many editors in turn
		expectedWithAvatars int // rows that carry an avatar
	}{
		{desc: "one editor made every change", editors: 1, expectedWithAvatars: 1},
		{desc: "every change has its own editor", editors: rows, expectedWithAvatars: avatarBudget / avatarBytes},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			mockController := gomock.NewController(t)
			s := newAuditLogServiceWithGetAccountByEnvironmentMock(t, mockController,
				accountproto.AccountV2_Role_Organization_OWNER, accountproto.AccountV2_Role_Environment_EDITOR)
			auditlogs := make([]*proto.AuditLog, 0, rows)
			for i := 0; i < rows; i++ {
				auditlogs = append(auditlogs, &proto.AuditLog{
					Id:     fmt.Sprintf("id-%d", i),
					Editor: &domaineventproto.Editor{Email: fmt.Sprintf("editor-%d@example.com", i%p.editors)},
				})
			}
			accounts := make([]*accountproto.AccountV2, 0, p.editors)
			for i := 0; i < p.editors; i++ {
				accounts = append(accounts, &accountproto.AccountV2{
					Email:          fmt.Sprintf("editor-%d@example.com", i),
					AvatarImage:    make([]byte, avatarBytes),
					AvatarFileType: "image/jpeg",
				})
			}
			s.auditLogStorage.(*v2alsmock.MockAuditLogStorage).EXPECT().ListAuditLogs(
				gomock.Any(), gomock.Any(),
			).Return(auditlogs, rows, int64(rows), nil)
			s.accountStorage.(*v2asmock.MockAccountStorage).EXPECT().GetAvatarAccountsV2(
				gomock.Any(), gomock.Any(),
			).Return(accounts, nil)

			baseURL := startAuditLogGateway(t, s)
			client := &http.Client{Timeout: 10 * time.Second}
			resp, err := client.Get(fmt.Sprintf("%s/v1/audit_logs?environmentId=ns0&pageSize=%d", baseURL, rows))
			require.NoError(t, err)
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, resp.StatusCode, string(body))

			var res proto.ListAuditLogsResponse
			require.NoError(t, protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal(body, &res))
			require.Len(t, res.AuditLogs, rows)
			assert.Len(t, res.AuditLogs[0].Editor.AvatarImage, avatarBytes, "the first row carries its editor's avatar")
			total, withAvatars := 0, 0
			for i, al := range res.AuditLogs {
				if len(al.Editor.AvatarImage) > 0 {
					withAvatars++
				}
				total += len(al.Editor.AvatarImage)
				if i >= p.editors {
					assert.Empty(t, al.Editor.AvatarImage, "row %d repeats an editor of an earlier row", i)
				}
			}
			assert.Equal(t, p.expectedWithAvatars, withAvatars)
			assert.LessOrEqual(t, total, avatarBudget)
		})
	}
}

// startAuditLogGateway serves s over gRPC on a loopback port, puts the REST
// gateway in front of it the way the web server does, and returns its base URL.
func startAuditLogGateway(t *testing.T, s *auditlogService) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	// Stands in for the server's auth interceptor, which puts the verified token in the context.
	withToken := func(
		ctx context.Context,
		req interface{},
		_ *grpc.UnaryServerInfo,
		handler grpc.UnaryHandler,
	) (interface{}, error) {
		ctx = context.WithValue(ctx, rpc.AccessTokenKey, &token.AccessToken{
			Email:         "test@example.com",
			IsSystemAdmin: true,
		})
		return handler(ctx, req)
	}
	server := grpc.NewServer(grpc.UnaryInterceptor(withToken))
	s.Register(server)
	go func() { _ = server.Serve(ln) }()
	t.Cleanup(server.Stop)
	grpcAddr := ln.Addr().String()

	gwLn, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	gwAddr := gwLn.Addr().String()
	require.NoError(t, gwLn.Close())
	g, err := gateway.NewGateway(gwAddr, gateway.WithLogger(zap.NewNop()))
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	require.NoError(t, g.Start(ctx, func(ctx context.Context, mux *runtime.ServeMux, opts []grpc.DialOption) error {
		return proto.RegisterAuditLogServiceHandlerFromEndpoint(ctx, mux, grpcAddr, opts)
	}))
	t.Cleanup(func() { g.Stop(time.Second) })
	require.Eventually(t, func() bool {
		conn, err := net.Dial("tcp", gwAddr)
		if err != nil {
			return false
		}
		return conn.Close() == nil
	}, 5*time.Second, 10*time.Millisecond, "gateway did not start listening")
	return "http://" + gwAddr
}
