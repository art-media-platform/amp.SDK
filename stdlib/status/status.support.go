// Package status provides Status, an error type carried on the wire: a stable
// numeric Code (declared in status.proto; values are wire-frozen), an optional
// human-readable message, and a TimeID for ordering and deduplication.
// It also declares shared error values and error-wrapping helpers.
package status

import (
	"errors"
	"fmt"
	"slices"

	"github.com/art-media-platform/amp.SDK/stdlib/tag"
	pkgerrors "github.com/pkg/errors"
	"google.golang.org/protobuf/proto"
)

func Annotate(err *error, msg string, args ...any) {
	if *err != nil {
		*err = pkgerrors.Wrapf(*err, msg, args...)
	}
}

func AddStack(err *error) {
	if *err != nil {
		*err = pkgerrors.WithStack(*err)
	}
}

var (
	ErrUnimplemented   = Code_Unimplemented.Error("not implemented")
	ErrInternal        = Code_AssertFailed.Error("internal error")
	ErrNotConnected    = Code_NotConnected.Error("not connected")
	ErrMalformedTx     = Code_MalformedTx.Error("malformed tx")
	ErrVerifyFailed    = Code_VerifySignatureFailed.Error("verification failed")
	ErrBadTxEdit       = Code_MalformedTx.Error("tx missing edit ID(s)")
	ErrBadTxOp         = Code_MalformedTx.Error("bad value byte range")
	ErrInvalidLogin    = Code_LoginFailed.Error("invalid login")
	ErrRequestExists   = Code_AlreadyExists.Error("request already exists")
	ErrContextNotFound = Code_RequestClosed.Error("context not found")
	ErrNothingToCommit = Code_CommitFailed.Error("nothing to commit")
	ErrAppNotFound     = Code_ItemNotFound.Error("app module not found")
	ErrAttrNotFound    = Code_ItemNotFound.Error("attribute not found")
	ErrItemNotFound    = Code_ItemNotFound.Error("item not found")
	ErrRequestClosed   = Code_RequestClosed.Error("request closed")
	ErrShuttingDown    = Code_ShuttingDown.Error("shutting down")
	ErrTimeout         = Code_Timeout.Error("timeout")
	ErrNoAuthToken     = Code_AuthFailed.Error("no auth token")
	ErrCancelled       = Code_Cancelled.Error("operation cancelled")

	// ErrEpochKeyNotFound means the epoch key needed for decryption or MemberProof
	// verification is not yet available in scoped custody. Callers should retain the
	// TxMsg and retry when the key arrives (e.g. via a MemberEpoch distribution).
	ErrEpochKeyNotFound = Code_KeyringNotFound.Error("epoch key not found")
)

// Error implements the standard Go error interface, returning the message or the Code name when the message is empty.
func (v *Status) Error() string {
	if v == nil {
		return "<nil>"
	}
	codeStr, exists := Code_name[int32(v.Code)]
	if !exists {
		codeStr = Code_name[int32(Code_Unnamed)]
	}

	if len(v.Message) == 0 {
		return codeStr
	}
	return v.Message
}

func (v *Status) TimeID() tag.UID {
	return tag.UID{v.TimeID_0, v.TimeID_1}
}

// firstStatus follows errors.As order, skipping typed nil matches so a later joined status can supply the code.
func firstStatus(err error) *Status {
	entry, ok := errors.AsType[*Status](err)
	if entry != nil || !ok {
		return entry
	}
	for ; err != nil; err = errors.Unwrap(err) {
		if joined, ok := err.(interface{ Unwrap() []error }); ok {
			for _, cause := range joined.Unwrap() {
				if entry := firstStatus(cause); entry != nil {
					return entry
				}
			}
			break
		}
	}
	return nil
}

// GetCode returns the first status code, Nil for a nil error, or Unnamed for an error without a status.
func GetCode(err error) Code {
	if err == nil {
		return Code_Nil
	}
	if entry := firstStatus(err); entry != nil {
		return entry.Code
	}
	return Code_Unnamed
}

// CodeOf preserves a cause's code through re-labeling and substitutes fallback for Unnamed.
func CodeOf(cause error, fallback Code) Code {
	if code := GetCode(cause); code != Code_Unnamed {
		return code
	}
	return fallback
}

// IsError reports whether the first status in err's tree carries one of the given codes.
func IsError(err error, errCodes ...Code) bool {
	entry := firstStatus(err)
	return entry != nil && slices.Contains(errCodes, entry.Code)
}

// AsStatus preserves a direct status. For a wrapped status it copies the first match with the outer error's message.
func AsStatus(err error) *Status {
	if err == nil {
		return nil
	}
	entry := firstStatus(err)
	if entry == nil {
		return Code_Unnamed.Wrap(err).(*Status)
	}
	if err == entry {
		return entry
	}
	result := proto.CloneOf(entry)
	result.Message = err.Error()
	return result
}

// Error returns a *Status with the given code and msg, stamped with a fresh TimeID.
// Returns nil if code == Code_Nil.
func (code Code) Error(msg string) error {
	if code == Code_Nil {
		return nil
	}
	tid := tag.NowID()
	return &Status{
		Code:     code,
		Message:  msg,
		TimeID_0: tid[0],
		TimeID_1: tid[1],
	}
}

// Errorf returns a *Status with the given code and msg.
// If one or more args are given, format is used as a format string.
func (code Code) Errorf(format string, msgArgs ...any) error {
	if code == Code_Nil {
		return nil
	}
	var msg string
	if len(msgArgs) == 0 {
		msg = format
	} else {
		msg = fmt.Sprintf(format, msgArgs...)
	}
	return code.Error(msg)
}

// Wrap returns a *Status with the given code and cause's message text; the cause chain is not retained.
// Returns nil if cause == nil.
func (code Code) Wrap(cause error) error {
	if cause == nil {
		return nil
	}
	return code.Error(cause.Error())
}

// Err returns a *Status with this code and no message; nil if code == Code_Nil.
func (code Code) Err() error {
	if code == Code_Nil {
		return nil
	}
	return code.Error("")
}
