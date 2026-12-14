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

package error

import (
	"errors"
	"fmt"
	"maps"
	"strconv"
	"strings"
)

const (
	AccountPackageName      = "account"
	FeaturePackageName      = "feature"
	SubscriptionPackageName = "subscription"
	NotificationPackageName = "notification"
	PushPackageName         = "push"
	TagPackageName          = "tag"
	EventCounterPackageName = "eventcounter"
	EnvironmentPackageName  = "environment"
	AuditlogPackageName     = "auditlog"
	AutoopsPackageName      = "autoops"
	CoderefPackageName      = "coderef"
	TeamPackageName         = "team"
	ExperimentPackageName   = "experiment"
	HoldoutPackageName      = "holdout"
	AuthPackageName         = "auth"
	AIChatPackageName       = "aichat"

	invalidPrefix = "Invalid"
)

// ErrorType is also used as the message key.
type ErrorType string

const (
	ErrorTypeNotFound                 ErrorType = "NotFoundError"
	ErrorTypeAlreadyExists            ErrorType = "AlreadyExistsError"
	ErrorTypeUnauthenticated          ErrorType = "UnauthenticatedError"
	ErrorTypePermissionDenied         ErrorType = "PermissionDeniedError"
	ErrorTypeUnexpectedAffectedRows   ErrorType = "UnexpectedAffectedRowsError"
	ErrorTypeInternal                 ErrorType = "InternalServerError"
	ErrorTypeFailedPrecondition       ErrorType = "FailedPreconditionError"
	ErrorTypeUnavailable              ErrorType = "UnavailableError"
	ErrorTypeAborted                  ErrorType = "AbortedError"
	ErrorTypeInvalidArgUnknown        ErrorType = "InvalidArgumentUnknownError"
	ErrorTypeInvalidArgEmpty          ErrorType = "InvalidArgumentEmptyError"
	ErrorTypeInvalidArgNil            ErrorType = "InvalidArgumentNilError"
	ErrorTypeInvalidArgNotMatchFormat ErrorType = "InvalidArgumentNotMatchFormatError"
	ErrorTypeInvalidArgDuplicated     ErrorType = "InvalidArgumentDuplicatedError"
	ErrorTypeExceededMax              ErrorType = "ExceededMaxError"
	ErrorTypeOutOfRange               ErrorType = "OutOfRangeError"
	ErrorTypeDifferentVariationsSize  ErrorType = "DifferentVariationsSizeError"

	// A variation cannot be deleted while something still references it.
	ErrorTypeVariationInUseByOffVariation     ErrorType = "VariationInUseByOffVariationError"
	ErrorTypeVariationInUseByDefaultStrategy  ErrorType = "VariationInUseByDefaultStrategyError"
	ErrorTypeVariationInUseByTargetingRule    ErrorType = "VariationInUseByTargetingRuleError"
	ErrorTypeVariationInUseByIndividualTarget ErrorType = "VariationInUseByIndividualTargetingError"
	ErrorTypeVariationInUseByPrerequisite     ErrorType = "VariationInUseByPrerequisiteError"
	ErrorTypeVariationInUseByFeatureFlagRule  ErrorType = "VariationInUseByFeatureFlagRuleError"
	ErrorTypeVariationInUseByHoldout          ErrorType = "VariationInUseByHoldoutError"
	ErrorTypeVariationInUseByExperiment       ErrorType = "VariationInUseByExperimentError"
)

type BktError struct {
	packageName  string
	errorType    ErrorType
	message      string
	wrappedError error
	field        string // optional

	embeddedKeyValues  map[string]string
	messageKeyOverride string
}

func (e *BktError) PackageName() string  { return e.packageName }
func (e *BktError) ErrorType() ErrorType { return e.errorType }

func (e *BktError) MessageKey() string {
	if e.messageKeyOverride != "" {
		return e.messageKeyOverride
	}
	return string(e.errorType)
}

func (e *BktError) WithMessageKey(key string) *BktError {
	e.messageKeyOverride = key
	return e
}

// WithEmbeddedKeyValues adds the values the console interpolates into the
// localized message. A nil map leaves the error as it is.
func (e *BktError) WithEmbeddedKeyValues(keyValues map[string]string) *BktError {
	if len(keyValues) == 0 {
		return e
	}
	if e.embeddedKeyValues == nil {
		e.embeddedKeyValues = make(map[string]string, len(keyValues))
	}
	maps.Copy(e.embeddedKeyValues, keyValues)
	return e
}
func (e *BktError) EmbeddedKeyValues() map[string]string { return e.embeddedKeyValues }

func (e *BktError) Error() string {
	msg := fmt.Sprintf("%s:%s", e.packageName, e.message)
	if e.field != "" {
		if strings.HasPrefix(string(e.errorType), invalidPrefix) {
			msg += fmt.Sprintf("[%s:%s]", e.field, e.errorType)
		} else {
			msg += fmt.Sprintf(", %s", e.field)
		}
	}
	if e.wrappedError != nil {
		return fmt.Sprintf("%s: %v", msg, e.wrappedError)
	}
	return msg
}

func (e *BktError) Unwrap() error { return e.wrappedError }
func (e *BktError) Wrap(err error) {
	e.wrappedError = errors.Join(e.wrappedError, err)
}

// AsVariationInUseError reports whether err says a variation is still referenced.
func AsVariationInUseError(err error) (*BktError, bool) {
	var bktErr *BktError
	if !errors.As(err, &bktErr) {
		return nil, false
	}
	switch bktErr.ErrorType() {
	case ErrorTypeVariationInUseByOffVariation,
		ErrorTypeVariationInUseByDefaultStrategy,
		ErrorTypeVariationInUseByTargetingRule,
		ErrorTypeVariationInUseByIndividualTarget,
		ErrorTypeVariationInUseByPrerequisite,
		ErrorTypeVariationInUseByFeatureFlagRule,
		ErrorTypeVariationInUseByHoldout,
		ErrorTypeVariationInUseByExperiment:
		return bktErr, true
	}
	return nil, false
}

func newBktError(pkg string, errorType ErrorType, message string) *BktError {
	return &BktError{
		packageName: pkg,
		errorType:   errorType,
		message:     message,
	}
}

func newBktFieldError(pkg string, errorType ErrorType, message string, field string) *BktError {
	return &BktError{
		packageName: pkg,
		errorType:   errorType,
		message:     message,
		field:       field,
		embeddedKeyValues: map[string]string{
			"field": field,
		},
	}
}

func NewErrorNotFound(pkg string, message string, field string) *BktError {
	return newBktFieldError(pkg, ErrorTypeNotFound, message, field)
}

func NewErrorAlreadyExists(pkg string, message string) *BktError {
	return newBktError(pkg, ErrorTypeAlreadyExists, message)
}

func NewErrorUnauthenticated(pkg string, message string) *BktError {
	return newBktError(pkg, ErrorTypeUnauthenticated, message)
}

func NewErrorPermissionDenied(pkg string, message string) *BktError {
	return newBktError(pkg, ErrorTypePermissionDenied, message)
}

func NewErrorUnexpectedAffectedRows(pkg string, message string) *BktError {
	return newBktError(pkg, ErrorTypeUnexpectedAffectedRows, message)
}

func NewErrorInternal(pkg string, message string) *BktError {
	return newBktError(pkg, ErrorTypeInternal, message)
}

func NewErrorFailedPrecondition(pkg string, message string) *BktError {
	return newBktError(pkg, ErrorTypeFailedPrecondition, message)
}

func NewErrorUnavailable(pkg string, message string) *BktError {
	return newBktError(pkg, ErrorTypeUnavailable, message)
}

func NewErrorAborted(pkg string, message string) *BktError {
	return newBktError(pkg, ErrorTypeAborted, message)
}

func NewErrorInvalidArgUnknown(pkg string, message string, field string) *BktError {
	return newBktFieldError(pkg, ErrorTypeInvalidArgUnknown, message, field)
}

func NewErrorInvalidArgEmpty(pkg string, message string, field string) *BktError {
	return newBktFieldError(pkg, ErrorTypeInvalidArgEmpty, message, field)
}

func NewErrorInvalidArgNil(pkg string, message string, field string) *BktError {
	return newBktFieldError(pkg, ErrorTypeInvalidArgNil, message, field)
}

func NewErrorInvalidArgNotMatchFormat(pkg string, message string, field string) *BktError {
	return newBktFieldError(pkg, ErrorTypeInvalidArgNotMatchFormat, message, field)
}

func NewErrorInvalidArgDuplicated(pkg string, message string, field string) *BktError {
	return newBktFieldError(pkg, ErrorTypeInvalidArgDuplicated, message, field)
}

func NewErrorExceededMax(pkg string, message string, field string, max int) *BktError {
	return &BktError{
		packageName: pkg,
		errorType:   ErrorTypeExceededMax,
		message:     message,
		field:       field,
		embeddedKeyValues: map[string]string{
			"field": field,
			"max":   strconv.Itoa(max),
		},
	}
}

func NewErrorOutOfRange(pkg string, message string, field string, min int, max int) *BktError {
	return &BktError{
		packageName: pkg,
		errorType:   ErrorTypeOutOfRange,
		message:     message,
		field:       field,
		embeddedKeyValues: map[string]string{
			"field": field,
			"min":   strconv.Itoa(min),
			"max":   strconv.Itoa(max),
		},
	}
}

func NewErrorDifferentVariationsSize(pkg string, message string) *BktError {
	return newBktError(pkg, ErrorTypeDifferentVariationsSize, message)
}

// NewErrorVariationInUse creates an error naming the reference that keeps a
// variation from being deleted. keyValues may be nil.
func NewErrorVariationInUse(
	pkg string,
	errorType ErrorType,
	message string,
	keyValues map[string]string,
) *BktError {
	embedded := make(map[string]string, len(keyValues))
	maps.Copy(embedded, keyValues)
	return &BktError{
		packageName:       pkg,
		errorType:         errorType,
		message:           message,
		embeddedKeyValues: embedded,
	}
}
