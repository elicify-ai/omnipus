package logger

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Issue #1604; notifications-spec.md §15.1 M3: log text must not retain credential fragments.
func Test1604LogAddressDropsCredentialFragments(t *testing.T) {
	const (
		userHead   = "cedarfog"
		userTail   = "maplemist"
		passHead   = "plumleaf"
		passTail   = "willowbark"
		fakeKey    = "tulipgrove"
		secondUser = "juniperbud"
		secondPass = "aldertwig"
	)
	for _, tc := range []struct {
		name        string
		username    string
		password    string
		commaJoined bool
	}{
		{name: "double_quote_in_username", username: userHead + `"` + userTail, password: passHead},
		{name: "double_quote_in_password", username: userHead, password: passHead + `"` + passTail},
		{name: "single_quote_in_username", username: userHead + "'" + userTail, password: passHead},
		{name: "single_quote_in_password", username: userHead, password: passHead + "'" + passTail},
		{name: "space_in_username", username: userHead + " " + userTail, password: passHead},
		{name: "space_in_password", username: userHead, password: passHead + " " + passTail},
		{name: "at_in_username", username: userHead + "@" + userTail, password: passHead},
		{name: "at_in_password", username: userHead, password: passHead + "@" + passTail},
		{name: "slash_in_username", username: userHead + "/" + userTail, password: passHead},
		{name: "slash_in_password", username: userHead, password: passHead + "/" + passTail},
		{name: "slash_after_numeric_password_prefix", username: userHead, password: "314159/" + passTail},
		{name: "at_before_slash_in_password", username: userHead, password: passHead + "@spruce/" + passTail},
		{name: "comma_in_username", username: userHead + "," + userTail, password: passHead},
		{name: "comma_in_password", username: userHead, password: passHead + "," + passTail},
		{name: "comma_joined_addresses", username: userHead, password: passHead, commaJoined: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			line := "provider reported endpoint=https://" + tc.username + ":" + tc.password + "@first.example:8443/v1"
			if tc.commaJoined {
				line += ",https://" + secondUser + ":" + secondPass + "@second.example/v2"
			}
			line += " api_key=" + fakeKey

			got, ok := MaskSecretText(line)
			require.True(t, ok, "masking must succeed for this log line")
			assertNoAddressFragment1604(t, got, "username", tc.username)
			assertNoAddressFragment1604(t, got, "password", tc.password)
			assertNoAddressFragment1604(t, got, "API key", fakeKey)
			if tc.commaJoined {
				assertNoAddressFragment1604(t, got, "second username", secondUser)
				assertNoAddressFragment1604(t, got, "second password", secondPass)
			}
		})
	}
}

func assertNoAddressFragment1604(t *testing.T, masked, field, value string) {
	t.Helper()
	const fragmentLen = 6
	for offset := 0; offset+fragmentLen <= len(value); offset++ {
		if strings.Contains(masked, value[offset:offset+fragmentLen]) {
			t.Errorf("masked line still contains a six-character %s fragment (credential byte offset %d)", field, offset)
			return
		}
	}
}
