package omnpkg_test

// BASE-T03 — the kind registry, per-kind reader caps, unknown kinds and
// duplicate registration (spec-base.md BASE-03, BASE-04, scenario BASE-S-05,
// dataset DBASE-1's unknown-kind rows).
//
// The spec's S-05 example names the unknown type "gizmo" in a build where
// only agents are registered. In this test binary gizmo IS the registered
// test kind, so the unknown-type role goes to "widget" — a type no build of
// this landing registers (Part 1: kinds are agent, skill, connector,
// agent_memory, workspace, work_files, knowledge).

import (
	"bytes"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// baseWidgetElement is an unowned element of the never-registered "widget"
// type with a small payload entry.
func baseWidgetElement(doc map[string]any, owner string) map[string]any {
	el := map[string]any{
		"type": "widget", "schema": 1, "source_id": "wg1", "name": "Widget",
		"files":    []any{"omnipus/widgets/wg1/main.txt"},
		"ref":      "widget:wg1",
		"requires": []any{},
	}
	if owner != "" {
		el["owner"] = owner
	}
	doc["files"].(map[string]any)["omnipus/widgets/wg1/main.txt"] =
		map[string]any{"sha256": sha256hex([]byte("widget body")), "size": len("widget body")}
	return el
}

func baseWidgetEntry(parts []tarEntry, body string) []tarEntry {
	return append(parts, tarEntry{Name: "omnipus/widgets/wg1/main.txt", Body: []byte(body)})
}

func TestBaseRegisteredKindElementChecked(t *testing.T) {
	resetBaseKinds(t)
	// BASE-03: a registered kind's elements go through its Check. The
	// gizmo element reaches baseGizmo.Check, whose fault answers
	// invalid_element with details element_type, element and file (S13).
	baseGizmo.checkFault = "gx1"
	parts, doc := baseV3Parts(t)
	baseExtraElement(doc, map[string]any{
		"type": "gizmo", "schema": 1, "source_id": "gx1", "name": "GX",
		"files":    []any{"omnipus/gizmos/gx1/main.txt"},
		"ref":      "gizmo:gx1",
		"requires": []any{},
	})
	doc["files"].(map[string]any)["omnipus/gizmos/gx1/main.txt"] =
		map[string]any{"sha256": sha256hex([]byte("gizmo body")), "size": len("gizmo body")}
	parts = append(parts, tarEntry{Name: "omnipus/gizmos/gx1/main.txt", Body: []byte("gizmo body")})
	bundle := baseRender(t, parts, doc)

	_, err := omnpkg.Verify(bytes.NewReader(bundle))
	require.Error(t, err, "the kind's Check refusal must refuse the upload")
	var pe *omnpkg.PackageError
	require.ErrorAs(t, err, &pe)
	require.Equal(t, "invalid_element", pe.Code, "S13: a kind Check refusal is invalid_element")
	require.Equal(t, "gizmo", pe.Detail["element_type"], "details.element_type")
	require.Equal(t, "gx1", pe.Detail["element"], "details.element")
	require.Equal(t, "omnipus/gizmos/gx1/main.txt", pe.Detail["file"], "details.file")
	require.Contains(t, baseGizmo.eventsOf("gizmo:gx1"), "check:gizmo:gx1",
		"BASE-03: the element went through the registered kind's Check")
}

func TestBaseKindFileCapLongestPrefixWins(t *testing.T) {
	resetBaseKinds(t)
	// BASE-03: a registered kind's MaxFileBytes is the per-entry reader cap
	// under its Prefix, longest prefix wins; agent files keep 1 MiB.
	//
	// gizmo   prefix omnipus/gizmos/      cap 1 MiB
	// biggizmo prefix omnipus/gizmos/big/  cap 10 MiB
	overGizmo := bytes.Repeat([]byte("g"), 1<<20+1) // over gizmo's cap
	underBig := bytes.Repeat([]byte("b"), 2<<20)    // over gizmo's cap, under biggizmo's

	build := func(body []byte, path, ref string) []byte {
		parts, doc := baseV3Parts(t)
		baseExtraElement(doc, map[string]any{
			"type": "biggizmo", "schema": 1, "source_id": "bg1", "name": "BG",
			"files":    []any{path},
			"ref":      ref,
			"requires": []any{},
		})
		doc["files"].(map[string]any)[path] =
			map[string]any{"sha256": sha256hex(body), "size": len(body)}
		parts = append(parts, tarEntry{Name: path, Body: body})
		return baseRender(t, parts, doc)
	}

	t.Run("over_the_kind_cap_is_refused", func(t *testing.T) {
		bundle := build(overGizmo, "omnipus/gizmos/ov/main.txt", "biggizmo:bg1")
		_, err := omnpkg.Verify(bytes.NewReader(bundle))
		require.Error(t, err, "1 MiB + 1 under omnipus/gizmos/ breaches the gizmo cap")
		var pe *omnpkg.PackageError
		require.ErrorAs(t, err, &pe)
		// The landed reader answers per-entry caps with package_too_large
		// (limit=agent_file for agents); a kind cap is the same reader rule.
		require.Equal(t, "package_too_large", pe.Code, "S13 keeps the landed cap code")
	})

	t.Run("longest_prefix_cap_wins_over_the_shorter_prefix", func(t *testing.T) {
		bundle := build(underBig, "omnipus/gizmos/big/bg/main.txt", "biggizmo:bg1")
		_, err := omnpkg.Verify(bytes.NewReader(bundle))
		require.NoError(t, err, "2 MiB under omnipus/gizmos/big/ is inside the 10 MiB biggizmo cap — the longest prefix decides")
	})

	t.Run("agent_files_keep_1_mib", func(t *testing.T) {
		overAgent := bytes.Repeat([]byte("s"), 1<<20+1)
		parts, doc := baseV3Parts(t)
		path := soulPath(testSourceID)
		doc["files"].(map[string]any)[path] =
			map[string]any{"sha256": sha256hex(overAgent), "size": len(overAgent)}
		for i := range parts {
			if parts[i].Name == path {
				parts[i].Body = overAgent
			}
		}
		raw := baseRender(t, parts, doc)
		_, err := omnpkg.Verify(bytes.NewReader(raw))
		require.Error(t, err, "BASE-03: the agent 1 MiB cap is unchanged")
	})
}

func TestBaseUnknownKinds(t *testing.T) {
	resetBaseKinds(t)

	t.Run("owned_unknown_kind_refuses", func(t *testing.T) {
		// BASE-S-05 / BASE-03: an element of an unregistered type that owns
		// nothing of its own but carries an owner → 422
		// element_type_not_supported naming the element (details.type,
		// details.element).
		parts, doc := baseV3Parts(t)
		widget := baseWidgetElement(doc, "agent:"+testSourceID)
		baseExtraElement(doc, widget)
		parts = baseWidgetEntry(parts, "widget body")
		raw = baseRender(t, parts, doc)

		_, err := omnpkg.Verify(bytes.NewReader(raw))
		require.Error(t, err, "an owned unknown kind is a refusal, not a skip")
		var pe *omnpkg.PackageError
		require.ErrorAs(t, err, &pe)
		require.Equal(t, "element_type_not_supported", pe.Code, "S-05: the refusal code")
		require.Equal(t, "widget", pe.Detail["type"], "details.type names the unknown kind")
		require.Equal(t, "wg1", pe.Detail["element"], "details.element names the element")
	})

	t.Run("unowned_unknown_kind_is_skipped", func(t *testing.T) {
		// BASE-S-05 second half: with the owned unknown element removed, the
		// unowned widget is listed in skipped_elements with reason
		// type_not_supported and the upload succeeds.
		parts, doc := baseV3Parts(t)
		widget := baseWidgetElement(doc, "")
		baseExtraElement(doc, widget)
		parts = baseWidgetEntry(parts, "widget body")
		raw := baseRender(t, parts, doc)

		m, _, err := omnpkg.ReadPackage(bytes.NewReader(raw))
		require.NoError(t, err, "an unowned unknown kind is skipped, not refused")
		skipped := omnpkg.SkippedElements(m)
		require.Len(t, skipped, 1, "exactly the widget is skipped")
		require.Equal(t, "widget", skipped[0].Type)
	})

	t.Run("no_element_of_a_registered_kind_refuses", func(t *testing.T) {
		// BASE-03: a bundle with no element of a registered importable kind
		// (only the unowned unknown widget) → no_supported_element.
		parts, doc := baseV3Parts(t)
		// remove both agent elements; only the widget stays
		widget := baseWidgetElement(doc, "")
		doc["elements"] = []map[string]any{widget}
		doc["counts"] = map[string]int{}
		delete(doc["selection"].(map[string]any), "agent_ids")
		doc["selection"].(map[string]any)["agent_ids"] = []any{}
		parts = baseWidgetEntry(parts, "widget body")
		raw := baseRender(t, parts, doc)

		_, err := omnpkg.Verify(bytes.NewReader(raw))
		require.Error(t, err, "nothing importable stays in the bundle")
		var pe *omnpkg.PackageError
		require.ErrorAs(t, err, &pe)
		require.Equal(t, "no_supported_element", pe.Code, "BASE-03: the landed code stays")
	})
}

func TestBaseKindRegistry(t *testing.T) {
	resetBaseKinds(t)

	t.Run("duplicate_registration_panics", func(t *testing.T) {
		// S3: RegisterKind panics on a duplicate Type. Re-registering the
		// gizmo kind must panic; the registry must not be poisoned
		// (KindOf still returns the single original).
		require.Panics(t, func() { omnpkg.RegisterKind(baseGizmo) },
			"S3: a duplicate Type panics")
		got, ok := omnpkg.KindOf("gizmo")
		require.True(t, ok)
		require.Equal(t, baseGizmo, got, "the original registration stays")
	})

	t.Run("kinds_returns_registered_kinds_in_order", func(t *testing.T) {
		// S3: Kinds() is in Order. Expected from the harness registrations:
		// dep 15, basememory 20, gizmo 30, biggizmo 31, ownedthing 35,
		// workspace 40 — ownedthing keeps a higher Order than its owner kind
		// gizmo (r3 S3 registration rule: an owned kind's Order exceeds each
		// owner kind's). Agents are the landed path, not a Kind (Q-BASE-3 A).
		kinds := omnpkg.Kinds()
		types := make([]string, 0, len(kinds))
		for _, k := range kinds {
			types = append(types, k.Info().Type)
		}
		require.Equal(t,
			[]string{"dep", "basememory", "gizmo", "biggizmo", "ownedthing", "workspace"},
			types, "S3: Kinds() is ordered by KindInfo.Order")
		for _, k := range kinds {
			again, ok := omnpkg.KindOf(k.Info().Type)
			require.True(t, ok, "KindOf finds every registered kind")
			require.Equal(t, k, again, "KindOf returns the registered instance")
		}
	})

	t.Run("kindof_unknown_type_is_a_bool_not_a_panic", func(t *testing.T) {
		_, ok := omnpkg.KindOf("widget")
		require.False(t, ok, "S3: KindOf reports unknown types with ok=false")
		_, ok = omnpkg.KindOf(strings.ToUpper("gizmo"))
		require.False(t, ok, "kind types are exact lowercase names")
	})
}
