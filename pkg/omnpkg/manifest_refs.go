package omnpkg

// checkManifestRefs applies the ref rules of format 3 and 4 (base BASE-02, S2) to a
// parsed manifest, before any other manifest rule and before any payload
// byte is read. Formats 1 and 2 are not checked. Every defect is 422
// manifest_mismatch with details.reason and details.element (the element's
// "<type>:<source_id>"):
//
//   - duplicate_ref: two elements carry the same ref (checked first);
//   - ref_mismatch: ref is not "<type>:<source_id>" (the ref splits at the
//     first colon, so a source ID may itself contain a colon);
//   - dangling_owner: the owner names no element of the bundle, or an owned
//     kind (non-empty OwnerTypes) carries no owner. Format 4 allows one
//     missing owner: a built-in agent that has a memory, for its memory only
//     (mayMissOwner);
//   - owner_not_allowed: the owner's type is not one the element's kind
//     allows (a root kind allows none);
//   - dangling_requires: a requires entry names no element of the bundle.
//
// The allowed owner types come from the registered kind; an element of a
// type this build does not register is checked for ref, duplicates and
// dangling refs only (its type is skipped later, type_not_supported).
func checkManifestRefs(m *Manifest) error {
	if m.FormatVersion < FormatVersionItems {
		return nil
	}
	// A ref written twice is duplicate_ref even when one of the two also
	// mismatches its own element, so the duplicates are found first.
	seen := make(map[string]bool, len(m.Elements))
	for _, el := range m.Elements {
		if el.Ref != "" && seen[el.Ref] {
			return refErr(ManifestReasonDuplicateRef, elementRef(el))
		}
		seen[el.Ref] = true
	}
	typeOf := make(map[string]string, len(m.Elements))
	for _, el := range m.Elements {
		if want := elementRef(el); el.Ref != want {
			return refErr(ManifestReasonRefMismatch, want)
		}
		typeOf[el.Ref] = el.Type
	}
	for _, el := range m.Elements {
		if err := checkElementOwner(m.FormatVersion, el, typeOf); err != nil {
			return err
		}
		for _, req := range el.Requires {
			if _, ok := typeOf[req]; !ok {
				return newErr(CodeManifestMismatch, "reason", ManifestReasonDanglingRequires,
					"element", elementRef(el), "ref", req)
			}
		}
	}
	return nil
}

// checkElementOwner applies the owner rules of one element.
func checkElementOwner(format int, el ManifestElement, typeOf map[string]string) error {
	k, known := KindOf(el.Type)
	var allowed []string
	if known {
		allowed = k.Info().OwnerTypes
	}
	if el.Owner == "" {
		if len(allowed) > 0 {
			return refErr(ManifestReasonDanglingOwner, elementRef(el))
		}
		return nil
	}
	ownerType, ok := typeOf[el.Owner]
	if !ok && mayMissOwner(format, el) {
		return nil
	}
	if !ok {
		return newErr(CodeManifestMismatch, "reason", ManifestReasonDanglingOwner,
			"element", elementRef(el), "ref", el.Owner)
	}
	if !known {
		return nil
	}
	for _, t := range allowed {
		if t == ownerType {
			return nil
		}
	}
	return newErr(CodeManifestMismatch, "reason", ManifestReasonOwnerNotAllowed,
		"element", elementRef(el), "ref", el.Owner)
}

// elementRef is the ref an element must carry: "<type>:<source_id>".
func elementRef(el ManifestElement) string { return el.Type + ":" + el.SourceID }

func refErr(reason, element string) *PackageError {
	return newErr(CodeManifestMismatch, "reason", reason, "element", element)
}
