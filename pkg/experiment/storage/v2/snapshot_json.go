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

package v2

import (
	"database/sql/driver"
	"errors"

	"google.golang.org/protobuf/encoding/protojson"

	proto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
)

// SnapshotJSON writes the feature_snapshot column: NULL for a nil snapshot.
type SnapshotJSON struct {
	Val *proto.FeatureSnapshot
}

func (o SnapshotJSON) Value() (driver.Value, error) {
	if o.Val == nil {
		return nil, nil
	}
	return enrollmentJSONMarshaler.Marshal(o.Val)
}

type SnapshotJSONScanner struct {
	Val **proto.FeatureSnapshot
}

func (o SnapshotJSONScanner) Scan(src interface{}) error {
	var bytes []byte
	switch s := src.(type) {
	case []byte:
		bytes = s
	case string:
		bytes = []byte(s)
	case nil:
		*o.Val = nil
		return nil
	default:
		return errors.New("incompatible type for SnapshotJSONScanner")
	}
	snapshot := &proto.FeatureSnapshot{}
	if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(bytes, snapshot); err != nil {
		return err
	}
	*o.Val = snapshot
	return nil
}
