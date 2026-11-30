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

package authz

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Target returns the account of email in the organization of the request's
// scope, disabled or not, or nil when there is none.
func (a *Access) Target(ctx context.Context, email string) (*Account, error) {
	if len(a.Scopes) == 0 {
		return nil, ErrMissingScope
	}
	return a.accounts.target(ctx, email, a.Scopes[0])
}

// target loads the account of another user, nil when there is none.
func (c *accountCache) target(ctx context.Context, email string, scope ScopeID) (*Account, error) {
	if c.accountLoader == nil {
		return nil, ErrInternal
	}
	account, err := c.accountLoader.Account(ctx, email, scope)
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return nil, nil
		}
		return nil, ErrInternal
	}
	if account == nil {
		return nil, nil
	}
	return &Account{AccountV2: account}, nil
}
