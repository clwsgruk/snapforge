package ledger

import "testing"

func TestApprovalBindingHashPreservesPersistedEncoding(t *testing.T) {
	for _, tc := range []struct {
		name     string
		bindings [4]string
		want     string
	}{
		{name: "ordered bindings", bindings: [4]string{"base", "patch", "validation", "staged"}, want: "d1749f50755a1a64460917978fb019d4264c95a041e895a234bc26bf0bbecf00"},
		{name: "empty bindings", want: "695e6e3a76cac61b0f75de2833be51173e4a6aec9dff8d19d10612772bd16b32"},
		{name: "JSON escaping", bindings: [4]string{"base<&>", "patch\"\\", "validation\n", "staged\u2028"}, want: "7dddd36397de68dc0105b8d93759045b5a66c6992364cc709460f4e43a3e80ea"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := approvalBindingHash(tc.bindings[0], tc.bindings[1], tc.bindings[2], tc.bindings[3]); got != tc.want {
				t.Fatalf("approval binding = %s, want persisted value %s", got, tc.want)
			}
		})
	}
}
