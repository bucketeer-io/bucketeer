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

// The enrollment column is NULL for an experiment without an enrollment, and
// a JSON object for an experiment with one. Whether the column is NULL is
// what tells the two apart: an enrollment on the default strategy of a flag
// with an empty sampling seed has an empty rule ID and an empty seed, and is
// still an enrollment.

var enrollmentJSONMarshaler = protojson.MarshalOptions{UseProtoNames: true}

// EnrollmentJSON writes the enrollment column: NULL for a nil enrollment,
// and its JSON otherwise, even when every field of it is empty.
type EnrollmentJSON struct {
	Val *proto.Enrollment
}

func (o EnrollmentJSON) Value() (driver.Value, error) {
	if o.Val == nil {
		return nil, nil
	}
	bytes, err := enrollmentJSONMarshaler.Marshal(o.Val)
	if err != nil {
		return nil, err
	}
	return bytes, nil
}

// EnrollmentJSONScanner reads the enrollment column. NULL gives a nil
// enrollment.
type EnrollmentJSONScanner struct {
	Val **proto.Enrollment
}

func (o EnrollmentJSONScanner) Scan(src interface{}) error {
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
		return errors.New("incompatible type for EnrollmentJSONScanner")
	}
	enrollment := &proto.Enrollment{}
	if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(bytes, enrollment); err != nil {
		return err
	}
	*o.Val = enrollment
	return nil
}
