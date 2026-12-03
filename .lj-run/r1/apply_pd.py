"""payload_disk step: add DiskPayloadSource and run each kind's Check over it
in VerifyFile. argv: pkg dir, source dir."""
import shutil
import sys

D, R1 = sys.argv[1], sys.argv[2]
shutil.copy(R1 + "payload_disk.go.txt", D + "payload_disk.go")
p = D + "reader.go"
s = open(p).read()
old = """	if err = checkRecordIdentityOnDisk(x.Manifest, payloadDir); err != nil {
		return nil, err
	}
	return &VerifyReport{FilesVerified: sortedFileNames(x.Manifest.Files)}, nil
}"""
new = """	if err = checkRecordIdentityOnDisk(x.Manifest, payloadDir); err != nil {
		return nil, err
	}
	if err = checkKindsOnDisk(x.Manifest, payloadDir); err != nil {
		return nil, err
	}
	return &VerifyReport{FilesVerified: sortedFileNames(x.Manifest.Files)}, nil
}

// checkKindsOnDisk runs each registered kind's Check over a DiskPayloadSource
// on the unpacked files (DLJ-7); an integrity error any Check met while
// reading fails the verify even if the kind returned nil (DLJ-18 (4)).
func checkKindsOnDisk(m *Manifest, payloadDir string) error {
	src, err := OpenDiskPayload(payloadDir, m)
	if err != nil {
		return err
	}
	defer src.Close()
	for _, el := range m.Elements {
		k, ok := KindOf(el.Type)
		if !ok {
			continue
		}
		if err = k.Check(el, m, src); err != nil {
			return err
		}
		if err = src.IntegrityErr(); err != nil {
			return err
		}
	}
	return nil
}"""
assert s.count(old) == 1
s = s.replace(old, new)
s = s.replace("// Each kind's Check over a DiskPayloadSource joins here with\n// payload_disk.go (BE2, next step).\n", "// Each registered kind's Check runs over a DiskPayloadSource on the\n// unpacked files.\n")
open(p, "w").write(s)
print("ok")
