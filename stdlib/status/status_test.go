package status_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/art-media-platform/amp.SDK/stdlib/status"
	"google.golang.org/protobuf/proto"
)

// Classification uses the first coded status in depth-first order. Materializing it preserves wire metadata and the full diagnostic.
func TestStatusClassification(t *testing.T) {
	inner := &status.Status{
		Code:     status.Code_NotReady,
		Message:  "waiting",
		Level:    3,
		Severity: status.Severity_Warning,
		TimeID_0: 1,
		TimeID_1: 2,
	}
	inner.ProtoReflect().SetUnknown([]byte{0x58, 0x01})
	once := fmt.Errorf("attach: %w", inner)
	var absent *status.Status
	for _, row := range []struct {
		name    string
		err     error
		code    status.Code
		message string
		coded   bool
	}{
		{"direct", inner, inner.Code, "waiting", true},
		{"wrapped", once, inner.Code, "attach: waiting", true},
		{"twice", fmt.Errorf("open: %w", once), inner.Code, "open: attach: waiting", true},
		{"joined", errors.Join(once, status.ErrTimeout), inner.Code, "attach: waiting\ntimeout", true},
		{"nil", nil, status.Code_Nil, "", false},
		{"plain", errors.New("disk"), status.Code_Unnamed, "disk", false},
		{"typed nil", absent, status.Code_Unnamed, "<nil>", false},
		{"joined typed nil", errors.Join(absent, once), inner.Code, "<nil>\nattach: waiting", true},
	} {
		t.Run(row.name, func(t *testing.T) {
			if got := status.GetCode(row.err); got != row.code {
				t.Errorf("GetCode = %v, want %v", got, row.code)
			}
			if status.IsError(row.err, row.code) != row.coded || status.IsError(row.err, status.Code_Timeout) {
				t.Errorf("IsError disagrees with first status for %s", row.name)
			}
			got := status.AsStatus(row.err)
			if row.err == nil {
				if got != nil {
					t.Errorf("AsStatus(nil) = %v", got)
				}
				return
			}
			if got == nil || got.Code != row.code || got.Message != row.message {
				t.Fatalf("AsStatus = %v, want %v %q", got, row.code, row.message)
			}
			if row.coded {
				want := proto.CloneOf(inner)
				want.Message = row.message
				if !proto.Equal(got, want) || inner.Message != "waiting" || (got == inner) != (row.err == inner) {
					t.Fatal("materializing the status changed its metadata, source message, or direct identity")
				}
			}
		})
	}
}
