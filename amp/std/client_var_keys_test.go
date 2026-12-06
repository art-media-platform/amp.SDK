package std

import (
	"strings"
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"
)

// TestClientVarKeysNameFields holds each ClientVarKeys code key to its field: a group's prefix, a dot and a field of that
// group's message, so a renamed field fails here rather than on a client that addresses the old name.
func TestClientVarKeysNameFields(t *testing.T) {
	groups := map[string]protoreflect.MessageDescriptor{
		ClientVarKeysDevicePrefix: (&DeviceVars{}).ProtoReflect().Descriptor(),
		ClientVarKeysMemberPrefix: (&MemberVars{}).ProtoReflect().Descriptor(),
	}
	keys := []string{
		ClientVarKeysUIScale,
		ClientVarKeysAudioLatency,
		ClientVarKeysDefaultSkybox,
		ClientVarKeysReticleStyle,
		ClientVarKeysReticleOverlay,
		ClientVarKeysVJDwell,
	}
	for _, key := range keys {
		prefix, field, cut := strings.Cut(key, ".")
		group := groups[prefix]
		if !cut || group == nil {
			t.Errorf("%q: no group prefix (%s, %s)", key, ClientVarKeysDevicePrefix, ClientVarKeysMemberPrefix)
			continue
		}
		if group.Fields().ByName(protoreflect.Name(field)) == nil {
			t.Errorf("%q: %s has no field %s", key, group.Name(), field)
		}
	}
}
