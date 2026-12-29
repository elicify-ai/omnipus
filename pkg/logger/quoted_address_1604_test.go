package logger

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Clean addresses in quoted provider messages (§15.1 M3).
func Test1604QuotedAddressCleaning(t *testing.T) {
	for _, tc := range []struct{ name, input, want string }{
		{"pair", "https://paper-linen:quiet-plum@host.example:8443/v1", "https://[redacted]@host.example:8443/v1"},
		{"one_part", "https://quiet-plum@host.example:8443/v1", "https://[redacted]@host.example:8443/v1"},
		{"slash", "https://paper-linen:quiet/plum@host.example:8443/v1", "https://[redacted]@host.example:8443/v1"},
		{"question", "https://paper-linen:quiet?plum@host.example:8443/v1", "https://[redacted]@host.example:8443/v1"},
		{"hash", "https://paper-linen:quiet#plum@host.example:8443/v1", "https://[redacted]@host.example:8443/v1"},
		{"two_at", "https://paper-linen:quiet@plum@host.example:8443/v1", "https://[redacted]@host.example:8443/v1"},
		{"escaped_json", `{"address":"https:\/\/paper-linen:quiet-plum@host.example:8443\/v1"}`, `{"address":"https:\/\/[redacted]@host.example:8443\/v1"}`},
		{"two_lines", "The provider replied:\nSee https://paper-linen:quiet-plum@host.example:8443/v1 for details.", "The provider replied:\nSee https://[redacted]@host.example:8443/v1 for details."},
		{"no_scheme", "See //paper-linen:quiet-plum@host.example:8443/v1 for details.", "See //[redacted]@host.example:8443/v1 for details."},
		{"bracketed_pair", "http://paper-linen:quiet-plum@[::1]:8080/v1", "http://[redacted]@[::1]:8080/v1"},
		{"earlier_rule_cleaned_name", "https://[redacted]:v/w@host.example", "https://[redacted]@host.example"},
		{"address_and_mail", `{"address":"https://paper-linen:quiet-plum@host.example:8443/v1","mail":"bird@sample.example"}`, `{"address":"https://[redacted]@host.example:8443/v1","mail":"bird@sample.example"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := MaskSecretText(tc.input)
			require.True(t, ok, "cleaning completed")
			assert.Equal(t, tc.want, got, "only the sign-in part of the address changes")
			again, ok := MaskSecretText(got)
			require.True(t, ok, "second cleaning completed")
			assert.Equal(t, got, again, "a second cleaning leaves the result unchanged")
		})
	}
}

func Test1604QuotedAddressControls(t *testing.T) {
	for _, tc := range []struct{ name, text string }{
		{"port", "https://host.example:8443/v1"},
		{"path", "https://host.example/v1/a@b"},
		{"port_and_path", "https://host.example:8443/v1/a@b"},
		{"bracketed_path", "http://[::1]:8080/v1/a@b"},
		{"bracketed_mail_query", "http://[2001:db8::5]:443/x?email=a@b.example"},
		{"query", "https://host.example/v1?to=a@b"},
		{"mail", "Contact bird@sample.example."},
		{"address_and_mail", `{"address":"https://host.example:8443/v1","mail":"bird@sample.example"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := MaskSecretText(tc.text)
			require.True(t, ok)
			assert.Equal(t, tc.text, got, "text without an address sign-in part stays byte for byte")
		})
	}
	t.Run("query_keys", func(t *testing.T) {
		got, ok := MaskSecretText("https://host.example/v1?key=quiet-plum&token=paper-linen&keep=yes")
		require.True(t, ok)
		assert.Equal(t, "https://host.example/v1?key=[redacted]&token=[redacted]&keep=yes", got, "the existing query key rules still clean both values")
	})
	t.Run("ambiguous", func(t *testing.T) {
		// The comma and mail address may be read as part of the first address.
		// A separate address makes the safety check observable without pinning
		// how much of the ambiguous line is kept.
		const ambiguous = "https://host.example:8443,bird@sample.example"
		const name, value = "misty-finch", "blue-cedar"
		got, ok := MaskSecretText(ambiguous + "\nhttps://" + name + ":" + value + "@other.example/v1")
		require.True(t, ok, "cleaning completed")
		var visible []string
		for _, part := range strings.Split(name+"-"+value, "-") {
			if strings.Contains(got, part) {
				visible = append(visible, part)
			}
		}
		assert.Empty(t, visible, "ambiguous surrounding text does not expose either sign-in part")
	})
}

// The address rule is scheme-independent; M6 still applies to an opaque host.
func Test1604QuotedAddressSchemes(t *testing.T) {
	for _, tc := range []struct{ name, input, want, marker string }{
		{
			"postgres", "postgres://paper-linen:quiet-plum@db.example:5432/inventory",
			"postgres://[redacted]@db.example:5432/inventory",
			"the postgres address keeps its endpoint and cleans the sign-in part",
		},
		{
			"redis", "redis://quiet-plum@cache.example:6379/2",
			"redis://[redacted]@cache.example:6379/2",
			"the redis address keeps its endpoint and cleans the sign-in part",
		},
		{
			"opaque_host", "https://paper-linen:quiet-plum@p1q2r3s4t5u6v7w8x9y0z1m2.example:8443/v1",
			"https://[redacted]@[redacted].example:8443/v1",
			"the sign-in part and opaque host label are both cleaned without changing the port or path",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := MaskSecretText(tc.input)
			require.True(t, ok, "cleaning completed")
			assert.Equal(t, tc.want, got, tc.marker)
		})
	}
}

func Test1604QuotedAddressBracketedPasswordQuery(t *testing.T) {
	got, ok := MaskSecretText("http://[::1]:8080/v1?password=Pa@ssw0rd1")
	require.True(t, ok)
	assert.Equal(t, "http://[::1]:8080/v1?password=[redacted]", got, "the bracketed host, port and path survive and the whole query value is cleaned")
}

// Named values are cleaned before address sign-in parts (§15.1 M3).
func Test1604QuotedAddressKeyOrder(t *testing.T) {
	for _, tc := range []struct{ name, input, want, marker string }{
		{
			"jdbc_property", "jdbc:sqlserver://db.example.com:1433;user=sa;password=P@ssw0rd",
			"jdbc:sqlserver://db.example.com:1433;user=sa;password=[redacted]",
			"the database address and user stay and the whole named value is cleaned",
		},
		{
			"slash_prefixed_key", "//password=Pa@ssw0rd1", "//password=[redacted]",
			"the slash-prefixed key stays and its whole value is cleaned",
		},
		{
			"bracketed_address_and_key", "http://u:p/w@[::1]/?password=Pa@ss",
			"http://[redacted]@[::1]/?password=[redacted]",
			"the sign-in part and named value are both cleaned without changing the address",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := MaskSecretText(tc.input)
			require.True(t, ok, "cleaning completed")
			assert.Equal(t, tc.want, got, tc.marker)
		})
	}
}
