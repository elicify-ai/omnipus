package config

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// clonedElsewhere are the fields a clone deliberately does not share with its
// source. Every other field must arrive on the clone.
var clonedElsewhere = map[string]string{
	"Config.sensitiveMu":                    "a lock belongs to one object",
	"Config.sensitiveCache":                 "rebuilt on first use from the carried values",
	"Config.channelOrderChanged":            "belongs to one unpublished write",
	"Config.Channels[x].WebhookURL":         "a secret, left out of JSON on purpose",
	"Config.Channels[x].ServiceAccountJSON": "a secret, left out of JSON on purpose",
}

var cloneUnfilledPrivate = map[string]string{
	"Config.Channels[x].allowFromText": "pending input, consumed while loading a channel",
	"Config.Providers[0].isVirtual":    "set only on a generated multi-key model",
}

// TestConfigClone_CarriesEveryField fills every field of a configuration,
// clones it and compares the two field by field. A field added later is
// covered without touching this test: one the clone drops is named here.
func TestConfigClone_CarriesEveryField(t *testing.T) {
	src := &Config{}
	fillForClone(t, reflect.ValueOf(src).Elem(), "Config", 0)
	src.channelOrder = map[string]uint64{"x": 7}
	src.registeredSensitive = []string{"registered-value"}
	src.agentEnvValues = []string{"env-value"}
	src.storedSensitiveSource = func() ([]string, error) { return nil, nil }
	src.agentEnvSource = func() ([]string, error) { return nil, nil }

	clone, err := src.Clone()
	require.NoError(t, err)

	for _, d := range cloneDifferences(reflect.ValueOf(src).Elem(), reflect.ValueOf(clone).Elem(), "Config") {
		t.Error(d)
	}
}

func fillForClone(t *testing.T, v reflect.Value, path string, depth int) {
	t.Helper()
	require.Less(t, depth, 25, "%s: nested too deep to fill", path)
	if !v.CanSet() {
		return // unexported: the caller sets those of Config itself
	}
	switch v.Addr().Interface().(type) {
	case *SandboxMode:
		v.SetString(string(SandboxModePermissive))
		return
	case *PromptInjectionLevel:
		v.SetString(string(PromptInjectionHigh))
		return
	case *SkillTrustLevel:
		v.SetString(string(SkillTrustAllowAll))
		return
	case *json.RawMessage:
		v.SetBytes([]byte(`"x"`))
		return
	case *time.Time:
		v.Set(reflect.ValueOf(time.Unix(1700000000, 0).UTC()))
		return
	case *SecureString:
		v.Set(reflect.ValueOf(*NewSecureString("secret-value")))
		return
	}
	switch v.Kind() {
	case reflect.Bool:
		v.SetBool(true)
	case reflect.String:
		v.SetString("x")
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(3)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(3)
	case reflect.Float32, reflect.Float64:
		v.SetFloat(0.5)
	case reflect.Interface:
		v.Set(reflect.ValueOf("x"))
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fillForClone(t, v.Elem(), path, depth+1)
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		fillForClone(t, v.Index(0), path+"[0]", depth+1)
	case reflect.Array:
		for i := range v.Len() {
			fillForClone(t, v.Index(i), fmt.Sprintf("%s[%d]", path, i), depth+1)
		}
	case reflect.Map:
		key, elem := reflect.New(v.Type().Key()).Elem(), reflect.New(v.Type().Elem()).Elem()
		fillForClone(t, key, path+"(key)", depth+1)
		fillForClone(t, elem, path+"[x]", depth+1)
		v.Set(reflect.MakeMap(v.Type()))
		v.SetMapIndex(key, elem)
	case reflect.Struct:
		for i := range v.NumField() {
			fillForClone(t, v.Field(i), path+"."+v.Type().Field(i).Name, depth+1)
		}
	default:
		t.Fatalf("%s: this test cannot fill a %s; teach it to", path, v.Kind())
	}
}

// cloneDifferences reads unexported fields too, so it compares by kind and
// never calls Interface.
func cloneDifferences(a, b reflect.Value, path string) []string {
	if _, skip := clonedElsewhere[path]; skip {
		return nil
	}
	if a.Kind() == reflect.Pointer || a.Kind() == reflect.Interface {
		if a.IsNil() || b.IsNil() {
			if a.IsNil() == b.IsNil() {
				return nil
			}
			return []string{path + ": set on one side only"}
		}
		return cloneDifferences(a.Elem(), b.Elem(), path)
	}
	switch a.Kind() {
	case reflect.Struct:
		var out []string
		for i := range a.NumField() {
			f := a.Type().Field(i)
			fieldPath := path + "." + f.Name
			isConfigPrivate := f.PkgPath == reflect.TypeFor[Config]().PkgPath()
			mustFill := a.Type() == reflect.TypeFor[Config]() || (isConfigPrivate && cloneUnfilledPrivate[fieldPath] == "")
			if mustFill && a.Field(i).IsZero() && clonedElsewhere[fieldPath] == "" {
				out = append(out, fieldPath+": not filled by this test; fill it")
				continue
			}
			out = append(out, cloneDifferences(a.Field(i), b.Field(i), fieldPath)...)
		}
		return out
	case reflect.Slice, reflect.Array:
		if a.Len() != b.Len() {
			return []string{fmt.Sprintf("%s: %d entries became %d", path, a.Len(), b.Len())}
		}
		var out []string
		for i := range a.Len() {
			out = append(out, cloneDifferences(a.Index(i), b.Index(i), fmt.Sprintf("%s[%d]", path, i))...)
		}
		return out
	case reflect.Map:
		if a.Len() != b.Len() {
			return []string{fmt.Sprintf("%s: %d entries became %d", path, a.Len(), b.Len())}
		}
		var out []string
		for _, k := range a.MapKeys() {
			if !b.MapIndex(k).IsValid() {
				out = append(out, fmt.Sprintf("%s[%s]: lost", path, k))
				continue
			}
			out = append(out, cloneDifferences(a.MapIndex(k), b.MapIndex(k), fmt.Sprintf("%s[%s]", path, k))...)
		}
		return out
	case reflect.Func:
		if a.IsNil() != b.IsNil() {
			return []string{path + ": set on one side only"}
		}
		return nil
	default:
		if !a.Equal(b) {
			return []string{fmt.Sprintf("%s: %v became %v", path, a, b)}
		}
		return nil
	}
}

// TestConfigClone_IsIndependentOfItsSource: changing the fields that are carried
// outside the JSON round-trip on the clone leaves the source as it was.
func TestConfigClone_IsIndependentOfItsSource(t *testing.T) {
	src := &Config{
		SkippedAgentIDs: []string{"first", "second"},
		UnknownFields:   map[string]json.RawMessage{"later_key": json.RawMessage(`"kept"`)},
	}
	clone, err := src.Clone()
	require.NoError(t, err)
	require.Equal(t, []string{"first", "second"}, clone.SkippedAgentIDs)
	require.Equal(t, `"kept"`, string(clone.UnknownFields["later_key"]))

	clone.SkippedAgentIDs[0] = "changed"
	copy(clone.UnknownFields["later_key"], `"lost"`)
	clone.UnknownFields["another"] = json.RawMessage(`1`)

	require.Equal(t, []string{"first", "second"}, src.SkippedAgentIDs)
	require.Equal(t, map[string]json.RawMessage{"later_key": json.RawMessage(`"kept"`)}, src.UnknownFields)
}
