package containerkit

import (
	"context"
	"errors"
	"fmt"
	"strings"

	composeerr "github.com/compose-spec/compose-go/v2/errdefs"
	cerrdefs "github.com/containerd/errdefs"
	"github.com/docker/cli/cli"
	"github.com/docker/compose/v5/pkg/api"
	"github.com/moby/moby/client"
)

// Error is the error every operation in this package returns. It records
// what was attempted and the classified cause, and unwraps to the original
// SDK error, so errors.Is and errors.As against SDK types keep working.
//
// Prefer the IsXxxError functions over inspecting Kind: one cause can match
// several of them (a missing image is both IsNotFoundError and, from
// Compose, IsComposeNotFoundError), while Kind records only the first.
type Error struct {
	Op       string    // the operation, such as "start" or "up"
	Resource string    // what it acted on, such as `container "web"`; may be empty
	Kind     ErrorKind // the first classification that matched the cause
	Err      error     // the cause
}

func (e *Error) Error() string {
	msg := "containerkit: " + e.Op
	if e.Resource != "" {
		msg += " " + e.Resource
	}
	if e.Err != nil {
		msg += ": " + e.Err.Error()
	}
	return msg
}

func (e *Error) Unwrap() error { return e.Err }

// ErrorKind classifies an [Error].
type ErrorKind int

// Error kinds, in the order they are tested.
const (
	KindUnknown ErrorKind = iota
	KindInvalidSpec
	KindConnectionFailed
	KindCanceled
	KindDeadlineExceeded
	KindNotFound
	KindAlreadyExists
	KindConflict
	KindInvalidArgument
	KindUnauthorized
	KindPermissionDenied
	KindUnavailable
	KindNotImplemented
	KindNotModified
	KindResourceExhausted
	KindFailedPrecondition
	KindAborted
	KindOutOfRange
	KindDataLoss
	KindInternal
	KindRedirect
	KindInvalidProject
	KindUnsupportedAttribute
	KindIncompatibleAttribute
	KindDisabledResource
	KindIncompatibleOptions
	KindUnsupportedFlag
	KindParsingFailed
	KindNoResources
	KindExitStatus
	KindAPIVersion
)

var kindNames = [...]string{
	"unknown", "invalid spec", "connection failed", "canceled", "deadline exceeded",
	"not found", "already exists", "conflict", "invalid argument", "unauthorized",
	"permission denied", "unavailable", "not implemented", "not modified",
	"resource exhausted", "failed precondition", "aborted", "out of range",
	"data loss", "internal", "redirect", "invalid project", "unsupported attribute",
	"incompatible attribute", "disabled resource", "incompatible options",
	"unsupported flag", "parsing failed", "no resources", "exit status", "api version",
}

func (k ErrorKind) String() string {
	if int(k) < len(kindNames) {
		return kindNames[k]
	}
	return fmt.Sprintf("ErrorKind(%d)", int(k))
}

// ErrInvalidSpec is the cause of every configuration error reported by a
// Validate method or by an operation that validates a spec.
var ErrInvalidSpec = errors.New("invalid spec")

// The checks below accept any error, wrapped or not, from this package or
// straight from the SDKs.

// IsInvalidSpecError reports a configuration error in a spec, project,
// Dockerfile or image build, caught before contacting the daemon.
func IsInvalidSpecError(err error) bool { return errors.Is(err, ErrInvalidSpec) }

// IsConnectionFailedError reports that the daemon could not be reached.
func IsConnectionFailedError(err error) bool { return client.IsErrConnectionFailed(err) }

// IsCanceledError reports a canceled context or a canceled Compose
// operation.
func IsCanceledError(err error) bool {
	return cerrdefs.IsCanceled(err) || errors.Is(err, context.Canceled) || errors.Is(err, api.ErrCanceled)
}

// IsDeadlineExceededError reports a context deadline or timeout.
func IsDeadlineExceededError(err error) bool {
	return cerrdefs.IsDeadlineExceeded(err) || errors.Is(err, context.DeadlineExceeded)
}

// IsNotFoundError reports a missing object: container, image, network,
// volume, service, plugin, node, secret, config, or Compose resource.
func IsNotFoundError(err error) bool {
	return cerrdefs.IsNotFound(err) || errors.Is(err, api.ErrNotFound) || errors.Is(err, composeerr.ErrNotFound)
}

// IsAlreadyExistsError reports an object that already exists.
func IsAlreadyExistsError(err error) bool {
	return cerrdefs.IsAlreadyExists(err) || errors.Is(err, api.ErrAlreadyExists)
}

// IsConflictError reports a conflict, such as a name in use or removing a
// running container without force.
func IsConflictError(err error) bool { return cerrdefs.IsConflict(err) }

// IsInvalidArgumentError reports a request the daemon rejected as invalid.
func IsInvalidArgumentError(err error) bool { return cerrdefs.IsInvalidArgument(err) }

// IsUnauthorizedError reports missing or wrong registry or daemon
// credentials.
func IsUnauthorizedError(err error) bool { return cerrdefs.IsUnauthorized(err) }

// IsPermissionDeniedError reports a forbidden operation.
func IsPermissionDeniedError(err error) bool {
	return cerrdefs.IsPermissionDenied(err) || errors.Is(err, api.ErrForbidden)
}

// IsUnavailableError reports a daemon or swarm that cannot serve the request
// right now, such as a swarm-only call on a node not in a swarm.
func IsUnavailableError(err error) bool { return cerrdefs.IsUnavailable(err) }

// IsNotImplementedError reports a feature the daemon or Compose does not
// implement.
func IsNotImplementedError(err error) bool {
	return cerrdefs.IsNotImplemented(err) || errors.Is(err, api.ErrNotImplemented)
}

// IsNotModifiedError reports a no-op, such as starting a running container.
func IsNotModifiedError(err error) bool { return cerrdefs.IsNotModified(err) }

// IsResourceExhaustedError reports exhausted daemon resources.
func IsResourceExhaustedError(err error) bool { return cerrdefs.IsResourceExhausted(err) }

// IsFailedPreconditionError reports an object in the wrong state for the
// operation.
func IsFailedPreconditionError(err error) bool { return cerrdefs.IsFailedPrecondition(err) }

// IsAbortedError reports an aborted operation.
func IsAbortedError(err error) bool { return cerrdefs.IsAborted(err) }

// IsOutOfRangeError reports a value outside the allowed range.
func IsOutOfRangeError(err error) bool { return cerrdefs.IsOutOfRange(err) }

// IsDataLossError reports unrecoverable data loss.
func IsDataLossError(err error) bool { return cerrdefs.IsDataLoss(err) }

// IsInternalError reports an internal daemon error.
func IsInternalError(err error) bool { return cerrdefs.IsInternal(err) }

// IsUnknownError reports an error the daemon or Compose classified as
// unknown.
func IsUnknownError(err error) bool {
	return cerrdefs.IsUnknown(err) || errors.Is(err, api.ErrUnknown)
}

// IsRedirectError reports an unexpected HTTP redirect from the daemon.
func IsRedirectError(err error) bool { return errors.Is(err, client.ErrRedirect) }

// IsInvalidProjectError reports a compose file the loader rejected.
func IsInvalidProjectError(err error) bool { return errors.Is(err, composeerr.ErrInvalid) }

// IsUnsupportedAttributeError reports a compose attribute this Compose
// version does not support.
func IsUnsupportedAttributeError(err error) bool { return errors.Is(err, composeerr.ErrUnsupported) }

// IsIncompatibleAttributeError reports compose attributes that cannot be
// used together.
func IsIncompatibleAttributeError(err error) bool { return errors.Is(err, composeerr.ErrIncompatible) }

// IsDisabledResourceError reports a service or resource that exists in the
// model but is disabled, for example by an inactive profile.
func IsDisabledResourceError(err error) bool { return errors.Is(err, composeerr.ErrDisabled) }

// IsComposeNotFoundError reports a resource missing from the compose model,
// as opposed to missing on the daemon.
func IsComposeNotFoundError(err error) bool {
	return errors.Is(err, composeerr.ErrNotFound) || errors.Is(err, api.ErrNotFound)
}

// IsIncompatibleOptionsError reports Compose operation options that cannot
// be honored together. [IncompatibleOptions] returns the details.
func IsIncompatibleOptionsError(err error) bool { return errors.Is(err, api.ErrIncompatibleOptions) }

// IsUnsupportedFlagError reports a Compose option this backend does not
// support.
func IsUnsupportedFlagError(err error) bool { return errors.Is(err, api.ErrUnsupportedFlag) }

// IsParsingFailedError reports input Compose could not parse.
func IsParsingFailedError(err error) bool { return errors.Is(err, api.ErrParsingFailed) }

// IsNoResourcesError reports a Compose operation that found nothing to act
// on, such as down on a project with no containers.
func IsNoResourcesError(err error) bool { return errors.Is(err, api.ErrNoResources) }

// IsExitStatusError reports a Compose run, exec or up that ended because a
// container exited non-zero. [ExitStatus] returns the code.
func IsExitStatusError(err error) bool {
	_, ok := ExitStatus(err)
	return ok
}

// IsAPIVersionError reports a call the daemon's API version is too old for,
// such as Images.Attestations on a daemon older than API 1.55. The Engine
// client reports this as plain text, so it is matched by message.
func IsAPIVersionError(err error) bool {
	return err != nil && strings.Contains(err.Error(), "requires API version ")
}

// ExitStatus returns the exit code carried by a Compose run, exec or up
// error.
func ExitStatus(err error) (int, bool) {
	var se cli.StatusError
	if errors.As(err, &se) {
		return se.StatusCode, true
	}
	var sep *cli.StatusError
	if errors.As(err, &sep) && sep != nil {
		return sep.StatusCode, true
	}
	return 0, false
}

// IncompatibleOptions returns the option names and reason from an
// [IsIncompatibleOptionsError] error.
func IncompatibleOptions(err error) (options []string, reason string, ok bool) {
	var e *api.IncompatibleOptionsError
	if errors.As(err, &e) {
		return e.Options, e.Reason, true
	}
	return nil, "", false
}

// KindOf returns the classification of err, or KindUnknown.
func KindOf(err error) ErrorKind {
	var e *Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return classify(err)
}

var kindChecks = []struct {
	kind ErrorKind
	is   func(error) bool
}{
	{KindInvalidSpec, IsInvalidSpecError},
	{KindConnectionFailed, IsConnectionFailedError},
	{KindCanceled, IsCanceledError},
	{KindDeadlineExceeded, IsDeadlineExceededError},
	{KindExitStatus, IsExitStatusError},
	{KindAPIVersion, IsAPIVersionError},
	{KindIncompatibleOptions, IsIncompatibleOptionsError},
	{KindInvalidProject, IsInvalidProjectError},
	{KindUnsupportedAttribute, IsUnsupportedAttributeError},
	{KindIncompatibleAttribute, IsIncompatibleAttributeError},
	{KindDisabledResource, IsDisabledResourceError},
	{KindNotFound, IsNotFoundError},
	{KindAlreadyExists, IsAlreadyExistsError},
	{KindConflict, IsConflictError},
	{KindInvalidArgument, IsInvalidArgumentError},
	{KindUnauthorized, IsUnauthorizedError},
	{KindPermissionDenied, IsPermissionDeniedError},
	{KindUnavailable, IsUnavailableError},
	{KindNotImplemented, IsNotImplementedError},
	{KindNotModified, IsNotModifiedError},
	{KindResourceExhausted, IsResourceExhaustedError},
	{KindFailedPrecondition, IsFailedPreconditionError},
	{KindAborted, IsAbortedError},
	{KindOutOfRange, IsOutOfRangeError},
	{KindDataLoss, IsDataLossError},
	{KindInternal, IsInternalError},
	{KindRedirect, IsRedirectError},
	{KindUnsupportedFlag, IsUnsupportedFlagError},
	{KindParsingFailed, IsParsingFailedError},
	{KindNoResources, IsNoResourcesError},
}

func classify(err error) ErrorKind {
	for _, c := range kindChecks {
		if c.is(err) {
			return c.kind
		}
	}
	return KindUnknown
}

// newError wraps err as an [*Error], or returns nil for a nil err.
func newError(op, resource string, err error) error {
	if err == nil {
		return nil
	}
	return &Error{Op: op, Resource: resource, Kind: classify(err), Err: err}
}

func wrapOp(op string, err error) error { return newError(op, "", err) }

func errf(format string, args ...any) error {
	return fmt.Errorf(format, args...)
}

// errList accumulates configuration errors on a builder.
type errList []error

func (l *errList) add(format string, args ...any) {
	*l = append(*l, fmt.Errorf(format, args...))
}

func (l errList) join(owner string) error {
	if len(l) == 0 {
		return nil
	}
	return newError("validate", owner, fmt.Errorf("%w: %w", ErrInvalidSpec, errors.Join(l...)))
}
