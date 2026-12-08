package containerkit

import (
	"context"
	"errors"
	"fmt"
	"testing"

	composeerr "github.com/compose-spec/compose-go/v2/errdefs"
	cerrdefs "github.com/containerd/errdefs"
	"github.com/docker/cli/cli"
	"github.com/docker/compose/v5/pkg/api"
)

func TestErrorClassification(t *testing.T) {
	cases := []struct {
		cause error
		is    func(error) bool
		kind  ErrorKind
	}{
		{cerrdefs.ErrNotFound, IsNotFoundError, KindNotFound},
		{cerrdefs.ErrConflict, IsConflictError, KindConflict},
		{cerrdefs.ErrAlreadyExists, IsAlreadyExistsError, KindAlreadyExists},
		{cerrdefs.ErrInvalidArgument, IsInvalidArgumentError, KindInvalidArgument},
		{cerrdefs.ErrUnauthenticated, IsUnauthorizedError, KindUnauthorized},
		{cerrdefs.ErrPermissionDenied, IsPermissionDeniedError, KindPermissionDenied},
		{cerrdefs.ErrUnavailable, IsUnavailableError, KindUnavailable},
		{cerrdefs.ErrNotImplemented, IsNotImplementedError, KindNotImplemented},
		{cerrdefs.ErrNotModified, IsNotModifiedError, KindNotModified},
		{cerrdefs.ErrResourceExhausted, IsResourceExhaustedError, KindResourceExhausted},
		{cerrdefs.ErrFailedPrecondition, IsFailedPreconditionError, KindFailedPrecondition},
		{cerrdefs.ErrAborted, IsAbortedError, KindAborted},
		{cerrdefs.ErrOutOfRange, IsOutOfRangeError, KindOutOfRange},
		{cerrdefs.ErrDataLoss, IsDataLossError, KindDataLoss},
		{cerrdefs.ErrInternal, IsInternalError, KindInternal},
		{context.Canceled, IsCanceledError, KindCanceled},
		{context.DeadlineExceeded, IsDeadlineExceededError, KindDeadlineExceeded},
		{api.ErrCanceled, IsCanceledError, KindCanceled},
		{api.ErrForbidden, IsPermissionDeniedError, KindPermissionDenied},
		{api.ErrNotFound, IsComposeNotFoundError, KindNotFound},
		{api.ErrUnsupportedFlag, IsUnsupportedFlagError, KindUnsupportedFlag},
		{api.ErrParsingFailed, IsParsingFailedError, KindParsingFailed},
		{api.ErrNoResources, IsNoResourcesError, KindNoResources},
		{&api.IncompatibleOptionsError{Options: []string{"Start.Wait"}, Reason: "r"}, IsIncompatibleOptionsError, KindIncompatibleOptions},
		{composeerr.ErrInvalid, IsInvalidProjectError, KindInvalidProject},
		{composeerr.ErrUnsupported, IsUnsupportedAttributeError, KindUnsupportedAttribute},
		{composeerr.ErrIncompatible, IsIncompatibleAttributeError, KindIncompatibleAttribute},
		{composeerr.ErrDisabled, IsDisabledResourceError, KindDisabledResource},
		{cli.StatusError{StatusCode: 3}, IsExitStatusError, KindExitStatus},
		{ErrInvalidSpec, IsInvalidSpecError, KindInvalidSpec},
	}
	for _, c := range cases {
		err := newError("op", "thing", fmt.Errorf("context: %w", c.cause))
		if !c.is(err) {
			t.Errorf("%v: check failed", c.cause)
		}
		if got := KindOf(err); got != c.kind {
			t.Errorf("%v: kind %v, want %v", c.cause, got, c.kind)
		}
		var e *Error
		if !errors.As(err, &e) || e.Op != "op" {
			t.Errorf("%v: not an *Error", c.cause)
		}
	}
	if code, ok := ExitStatus(newError("run", "", cli.StatusError{StatusCode: 7})); !ok || code != 7 {
		t.Error("ExitStatus")
	}
	if opts, _, ok := IncompatibleOptions(newError("up", "", &api.IncompatibleOptionsError{Options: []string{"A"}})); !ok || opts[0] != "A" {
		t.Error("IncompatibleOptions")
	}
	if IsNotFoundError(newError("x", "", cerrdefs.ErrConflict)) {
		t.Error("false positive")
	}
}

func TestSpecErrorsAreTyped(t *testing.T) {
	err := NewContainer("x").Validate()
	if !IsInvalidSpecError(err) || KindOf(err) != KindInvalidSpec {
		t.Fatalf("%v", err)
	}
}
