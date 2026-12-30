import hashlib
import os
import stat
import sys

def obj_hash(kind, data):
    return hashlib.sha1(kind + b" " + str(len(data)).encode() + b"\0" + data).digest()

def tree_hash(root):
    entries = []
    for de in os.scandir(root):
        if de.name == ".git":
            continue
        name = de.name.encode()
        st = os.lstat(de.path)
        if stat.S_ISLNK(st.st_mode):
            data = os.readlink(de.path).encode()
            entries.append((0o120000, name, obj_hash(b"blob", data), b""))
        elif stat.S_ISDIR(st.st_mode):
            entries.append((0o40000, name, tree_hash(de.path), b"/"))
        elif stat.S_ISREG(st.st_mode):
            with open(de.path, "rb") as f:
                data = f.read()
            mode = 0o100755 if (st.st_mode & 0o111) else 0o100644
            entries.append((mode, name, obj_hash(b"blob", data), b""))
    entries.sort(key=lambda x: x[1] + x[3])
    raw = b"".join(("%o " % mode).encode() + name + b"\0" + sha for mode, name, sha, _ in entries)
    return obj_hash(b"tree", raw)

root = sys.argv[1]
if not os.path.isdir(root):
    sys.exit("not a directory: " + root)
print(tree_hash(root).hex())
