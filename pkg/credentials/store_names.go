// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package credentials

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"unicode/utf8"
)

// Stored keys with any bytes stay deletable.
//
// JSON object keys are text: encoding/json replaces every byte that is not
// valid UTF-8 with U+FFFD when it writes a map key. A credential saved under
// such a name would then load under a different name, so Get and Delete could
// never find it again. To keep the exact bytes across the save/load round trip,
// an entry whose name is not valid UTF-8 is written to a separate object,
// "credentials_raw_names", keyed by the unpadded base64url form of the name.
// Every name that is valid UTF-8 stays in "credentials" exactly as before, and
// the extra object is omitted when it is empty, so existing files load and
// save unchanged.

// rawNamesEncoding encodes names that are not valid UTF-8 for the
// credentials_raw_names object.
var rawNamesEncoding = base64.RawURLEncoding

// storeFileFields is storeFile without its JSON methods, so the methods below
// can reuse the default field encoding without recursing.
type storeFileFields storeFile

// storeFileWire is the on-disk shape of storeFile.
type storeFileWire struct {
	storeFileFields
	RawNameCredentials map[string]encEntry `json:"credentials_raw_names,omitempty"`
}

// MarshalJSON writes credentials whose name is not valid UTF-8 under
// credentials_raw_names, so the exact name bytes survive the round trip.
// sf itself is not modified.
func (sf storeFile) MarshalJSON() ([]byte, error) {
	wire := storeFileWire{storeFileFields: storeFileFields(sf)}
	for name := range sf.Credentials {
		if !utf8.ValidString(name) {
			wire.Credentials, wire.RawNameCredentials = splitRawNameCredentials(sf.Credentials)
			break
		}
	}
	return json.Marshal(wire)
}

// splitRawNameCredentials returns the entries with a valid UTF-8 name and,
// separately, the other entries keyed by their encoded name.
func splitRawNameCredentials(all map[string]encEntry) (text, raw map[string]encEntry) {
	text = make(map[string]encEntry, len(all))
	raw = make(map[string]encEntry)
	for name, entry := range all {
		if utf8.ValidString(name) {
			text[name] = entry
		} else {
			raw[rawNamesEncoding.EncodeToString([]byte(name))] = entry
		}
	}
	return text, raw
}

// UnmarshalJSON reads credentials_raw_names back into Credentials under the
// exact name bytes. An entry there whose key does not decode to a name that is
// not valid UTF-8 is refused: only MarshalJSON writes that object.
func (sf *storeFile) UnmarshalJSON(data []byte) error {
	var wire storeFileWire
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	if len(wire.RawNameCredentials) > 0 && wire.Credentials == nil {
		wire.Credentials = make(map[string]encEntry, len(wire.RawNameCredentials))
	}
	for encoded, entry := range wire.RawNameCredentials {
		name, err := rawNamesEncoding.DecodeString(encoded)
		if err != nil {
			return fmt.Errorf("credentials_raw_names: key %q is not unpadded base64url: %w", encoded, err)
		}
		if utf8.Valid(name) {
			return fmt.Errorf("credentials_raw_names: key %q holds a valid UTF-8 name, which belongs under credentials", encoded)
		}
		wire.Credentials[string(name)] = entry
	}
	*sf = storeFile(wire.storeFileFields)
	return nil
}
