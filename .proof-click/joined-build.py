"""Reuse the verified build sequence for the joined versions, not the legacy tree digests."""
from pathlib import Path
import sys

OLD_R = 'dbec1bfaf00899cda2df5d41e3399e7003d2d88f'
JOIN_R = 'c982d971e744510fe154cae03cdd21a68bf5128c'
JOIN_N = '4bd8657a918bcc5f5601bbb0ace135e357e209a1'


def make(kit, dest):
    prior = kit.parent / '.proof-return'
    data = (prior / 'build.sh').read_text()
    adjustments = {
        f'R={OLD_R}\n': f'R={JOIN_R}\n',
        '$kit/scope.sha256': '$root/.proof-click/joined-scope.sha256',
        ' if [[ $version == N ]]; then gzip -dc "$kit/$sha.patch.gz" | g apply --index --whitespace=nowarn -; fi':
            f' gzip -dc "$root/.proof-click/{JOIN_R}.patch.gz" | g apply --index --whitespace=nowarn -\n'
            f' if [[ $version == N ]]; then gzip -dc "$root/.proof-click/{JOIN_N}.patch.gz" | g apply --index --whitespace=nowarn -; fi',
    }
    # Refuse to derive a runner from an unrecognized build script.
    for old,new in adjustments.items():
        if data.count(old) != 1:
            raise ValueError('prior build script does not match exact adapter anchors')
        data=data.replace(old,new)
    with dest.open('x') as out:
        out.write(data)
    print('CLICK_JOINED_BUILD_ADAPTER ready=true')


if __name__ == '__main__':
    make(*map(Path,sys.argv[1:]))
