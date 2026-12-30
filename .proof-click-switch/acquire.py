"""Read only the manifest and Linux member of the already published Actions artifact."""
import gzip
import hashlib
import io
import json
from pathlib import Path
import subprocess
import sys
import urllib.error
import urllib.parse
import urllib.request
import zipfile

HEAD='4bd8657a918bcc5f5601bbb0ace135e357e209a1'
BUILT='aa6fa3803aaf5ba73a9180d4615e1719e29872de'
TREE='148d92894a326ed249c50f939c7cb70d4b9ef734'
RUN='52690443543'
ARTIFACT='18217111108'
ENTRY='omnipus-linux-amd64'


class Range(io.RawIOBase):
    def __init__(self,url,size):
        self.url=url; self.size=size; self.pos=0
    def seekable(self): return True
    def readable(self): return True
    def tell(self): return self.pos
    def seek(self,offset,whence=0):
        self.pos=(0,self.pos,self.size)[whence]+offset
        if self.pos<0: raise ValueError('negative zip seek')
        return self.pos
    def read(self,n=-1):
        n=min(self.size-self.pos,n if n>=0 else self.size)
        if n<=0: return b''
        if n>16*1024*1024: raise ValueError('refusing large in-memory artifact read')
        span=f'bytes={self.pos}-{self.pos+n-1}'
        with urllib.request.urlopen(urllib.request.Request(self.url,headers={'Range':span}),timeout=30) as reply:
            if reply.status!=206 or reply.headers.get('Content-Range')!=f'{span.replace("="," ")}/{self.size}':
                raise ValueError('artifact host did not honor exact range')
            data=reply.read(n+1)
        if len(data)!=n: raise ValueError('truncated artifact range')
        self.pos+=n
        return data


def acquire(dest):
    root='repos/elicify-ai/omnipus/actions/artifacts/'+ARTIFACT
    metadata=json.loads(subprocess.check_output(['gh','api',root]))
    if metadata['expired'] or metadata['name']!=f'candidate-binaries-{BUILT}-{RUN}-1':
        raise ValueError('unexpected artifact metadata')
    commit=subprocess.check_output(['git','rev-parse',f'{HEAD}^{{tree}}',f'{BUILT}^{{tree}}'],text=True).splitlines()
    if commit!=[TREE,TREE]: raise ValueError('candidate source trees differ')
    # Keep temporary authorization and signed redirect in process memory, not stdout, argv, or disk.
    class NoRedirect(urllib.request.HTTPRedirectHandler):
        def redirect_request(self,*a,**kw): return None
    opener=urllib.request.build_opener(NoRedirect())
    token=subprocess.check_output(['gh','auth','token'],stderr=subprocess.DEVNULL,text=True).strip()
    request=urllib.request.Request('https://api.github.com/'+root+'/zip',headers={'Authorization':'Bearer '+token,'Accept':'application/vnd.github+json'})
    try:
        opener.open(request,timeout=20).close()
        raise ValueError('expected an Actions archive redirect')
    except urllib.error.HTTPError as error:
        url=error.headers.get('Location','')
        code=error.code
        error.close()
    dest_url=urllib.parse.urlsplit(url)
    if code!=302 or dest_url.scheme!='https' or not dest_url.hostname or not dest_url.hostname.endswith(('.blob.core.windows.net','.githubusercontent.com')):
        raise ValueError('unexpected artifact redirect host or status')
    with zipfile.ZipFile(Range(url,metadata['size_in_bytes'])) as z:
        names=z.namelist()
        allowed={ENTRY,'omnipus-linux-arm64','omnipus-darwin-amd64','omnipus-darwin-arm64','omnipus-windows-amd64.exe','manifest.json'}
        if len(names)!=len(allowed) or set(names)!=allowed: raise ValueError('unexpected published artifact entries')
        payload=z.read('manifest.json')
        m=json.loads(payload)
        if m['built_commit_sha']!=BUILT or m['creation_context']['pull_request_head_sha']!=(HEAD if HEAD!=BUILT else None) or m['creation_context']['run_id']!=RUN or m['cgo_enabled']!='0':
            raise ValueError('candidate build provenance mismatch')
        [entry]=[x for x in m['binaries'] if x['filename']==ENTRY and x['platform']=='linux/amd64']
        if z.getinfo(ENTRY).file_size!=entry['size_bytes'] or not 1<=entry['size_bytes']<=260_000_000: raise ValueError('candidate size mismatch')
        digest=hashlib.sha256()
        with z.open(ENTRY) as binary, (dest/'candidate-linux.gz').open('xb') as raw_out, gzip.GzipFile(fileobj=raw_out,mode='wb',mtime=0,compresslevel=1,filename='') as out:
            while data:=binary.read(12*1024*1024):
                digest.update(data); out.write(data)
        if digest.hexdigest()!=entry['sha256']: raise ValueError('candidate checksum mismatch')
        with (dest/'candidate-manifest.json').open('xb') as out: out.write(payload)
    print(f'SWITCH_ARTIFACT run={RUN} tree={TREE} linux_sha256={digest.hexdigest()} gzip_bytes={(dest/"candidate-linux.gz").stat().st_size}')


if __name__=='__main__':
    if len(sys.argv)>2 and sys.argv[2]=='R':
        HEAD=BUILT='c982d971e744510fe154cae03cdd21a68bf5128c'
        TREE='a9d8fd7e86e9e1fa74ec9f44ce9fb6e3234e2bef'
        RUN='52685736989'
        ARTIFACT='18214632562'
    try: acquire(Path(sys.argv[1]))
    except (OSError,ValueError,TypeError,KeyError,zipfile.BadZipFile,subprocess.CalledProcessError) as err:
        if isinstance(err,ValueError): print('SWITCH_ARTIFACT_STOP '+str(err),file=sys.stderr)
        else: print('SWITCH_ARTIFACT_STOP '+type(err).__name__,file=sys.stderr)
        sys.exit(1)
