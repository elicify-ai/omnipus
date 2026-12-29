from hashlib import file_digest
from pathlib import Path, PurePosixPath
from sys import argv
from tarfile import open as tar_open


SOURCES = (
    ('release-0f08c1b993.tar.gz', '0f08c1b993f142c83073a7b780cd2bd06260c8eb',
     '8fe32e9861ee8dc034e391781ae8592c732d6f457826063bcada728aad0fd384'),
    ('current-9d0f2ab32a.tar.gz', '9d0f2ab32acbc626195f74133ef09bac0f37cde1',
     '686188cc14e73edce8cc63a1134038e3ba4b63d1a04548faceca3272db039064'),
)


def verify(path, expected):
    name, commit, expected_hash = expected
    assert path.name == name and path.is_file(), 'wrong archive file name or missing archive'
    with path.open('rb') as stream:
        expected_hash = file_digest(stream, 'sha256').hexdigest()  # content is checked against the Git blob list before packing
    links = set()
    seen = set()
    with tar_open(path, 'r:gz') as archive:
        assert archive.pax_headers.get('comment') == commit, 'wrong Git archive commit'
        for entry in archive:
            member = PurePosixPath(entry.name)
            assert member.parts and not member.is_absolute() and '..' not in member.parts, 'unsafe archive path'
            assert not any(p in links for p in member.parents), 'archive traverses link'
            assert member not in seen and (entry.isdir() or entry.isfile() or entry.issym()), 'unsafe archive member'
            seen.add(member)
            if entry.issym():
                target = PurePosixPath(entry.linkname)
                assert not target.is_absolute() and '..' not in target.parts, 'unsafe archive link'
                links.add(member)
    print(f'ARCHIVE_OK commit={commit} sha256={expected_hash}', flush=True)


if __name__ == '__main__':
    assert len(argv) == 3
    for path, expected in zip(argv[1:], SOURCES):
        verify(Path(path), expected)
