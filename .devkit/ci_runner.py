#!/usr/bin/env python3
"""Portable CI runner (Python stdlib only). No model credentials or DevKit state."""
import hashlib, json, os, pathlib, platform, re, stat, subprocess, sys, zipfile
import gzip, plistlib, shutil, struct, tarfile, tempfile, secrets
P = pathlib.Path
TARGETS = {
    'macos-arm64': ('macos-15', 'darwin', 'arm64'),
    'macos-amd64': ('macos-15-intel', 'darwin', 'amd64'),
    'windows-amd64': ('windows-2025', 'windows', 'amd64'),
    'windows-arm64': ('windows-11-arm', 'windows', 'arm64'),
    'linux-amd64': ('ubuntu-24.04', 'linux', 'amd64'),
    'linux-arm64': ('ubuntu-24.04-arm', 'linux', 'arm64'),
}
WORKFLOW = '.github/workflows/devkit-ci.yml'
CONFIG = '.devkit/ci.json'
RUNNER = '.devkit/ci_runner.py'
PROFILES = ('mygo-native', 'go-cli', 'python-package', 'node-web', 'custom')
SHA = re.compile(r'[0-9a-f]{40}')
REPO = re.compile(r'[A-Za-z0-9][A-Za-z0-9_.-]*/[A-Za-z0-9][A-Za-z0-9_.-]*')
SLUG = re.compile(r'[A-Za-z0-9][A-Za-z0-9_.-]{0,63}')
class CIError(Exception): pass

def require(condition, message):
    if not condition: raise CIError(message)

def sha256(p):
    h = hashlib.sha256()
    with p.open('rb') as f:
        for data in iter(lambda: f.read(1024*1024), b''): h.update(data)
    return h.hexdigest()

def argv_list(value):
    return isinstance(value,list) and bool(value) and all(isinstance(a,list) and a and all(isinstance(x,str) and x and '\x00' not in x for x in a) for a in value)

def valid_windows_executable(name):
    """Validate one Win32 filename on any host, without changing its Unicode spelling."""
    if not isinstance(name, str) or not name.lower().endswith('.exe'):
        return False
    if not name[:-4] or name[:-4] in ('.', '..') or any(ord(ch) < 32 or ch in '<>:"/\\|?*' for ch in name):
        return False
    if name.endswith((' ', '.')):
        return False
    try:
        if len(name.encode('utf-16-le')) // 2 > 255:
            return False
    except UnicodeEncodeError:
        return False
    # Windows device aliases are reserved even with extensions, including
    # COM/LPT superscript digits. Spaces immediately before a dot are unsafe.
    base = name.split('.', 1)[0].rstrip(' ').upper()
    if base in {'CON', 'PRN', 'AUX', 'NUL', 'CONIN$', 'CONOUT$'} or re.fullmatch(r'(?:COM|LPT)[1-9¹²³]', base):
        return False
    return True

def validate(c):
    require(isinstance(c,dict) and c.get('schema')==1 and c.get('required') is True,'Invalid CI schema/required policy')
    require(c.get('profile') in PROFILES, 'Unknown CI profile')
    require(isinstance(c.get('repository'),str) and REPO.fullmatch(c['repository']), 'Expected github.com owner/repo')
    require(isinstance(c.get('name'),str) and SLUG.fullmatch(c['name']) and c['name'] not in ('.','..'), 'Invalid package name')
    ts=c.get('targets'); require(isinstance(ts,list) and ts and all(isinstance(t,str) and t in TARGETS for t in ts) and len(set(ts))==len(ts),'Invalid native targets')
    if c['profile']=='mygo-native':
        smoke=c.get('smoke'); require(isinstance(smoke,dict) and set(smoke)=={'linux_slug','windows_executable'},'MyGo requires explicit smoke configuration')
        require(isinstance(smoke['linux_slug'],str) and SLUG.fullmatch(smoke['linux_slug']) and smoke['linux_slug'] not in ('.','..'),'Invalid Linux app slug')
        require(valid_windows_executable(smoke['windows_executable']), 'Invalid installed Windows executable name (expected a safe Unicode .exe basename)')
    if c['profile']=='go-cli':
        pkg=c.get('go_package','.'); require(isinstance(pkg,str) and (pkg=='.' or re.fullmatch(r'\./[A-Za-z0-9_./-]+',pkg)) and '..' not in pkg.split('/'),'Invalid Go main package')
    if c['profile']=='custom':
        require(argv_list(c.get('setup')) or c.get('setup')==[], 'Custom setup must be argv arrays')
        require(argv_list(c.get('checks')) and argv_list(c.get('build')), 'Custom checks and builds must be nonempty argv arrays')
        require(isinstance(c.get('required_suffixes'),list) and c['required_suffixes'] and all(isinstance(x,str) and re.fullmatch(r'\.[A-Za-z0-9.]{1,24}',x) for x in c['required_suffixes']), 'Custom output suffixes required')
    if c.get('extra_checks') is not None: require(argv_list(c['extra_checks']), 'Invalid extra checks')
    return c

def native_target():
    osname={'Darwin':'macos','Windows':'windows','Linux':'linux'}.get(platform.system())
    arch={'amd64':'amd64','x86_64':'amd64','arm64':'arm64','aarch64':'arm64'}.get(platform.machine().lower())
    return f'{osname}-{arch}'

def run(args, env=None):
    print('RUN',json.dumps(args),flush=True)
    # npm.cmd is a Windows launcher; only fixed npm commands are passed here.
    if os.name=='nt' and args[0]=='npm': args=['npm.cmd',*args[1:]]
    subprocess.run(args,env=env,check=True,timeout=1800)

def expected_suffixes(c,target):
    p=c['profile']
    if p=='mygo-native': return ['.dmg'] if target.startswith('macos') else ['.exe'] if target.startswith('windows') else ['.deb','.tar.gz']
    if p=='go-cli': return ['.exe'] if target.startswith('windows') else []
    if p=='python-package': return ['.whl']
    if p=='node-web': return []
    return c['required_suffixes']

def output_files(out):
    require(out.is_dir() and not out.is_symlink(),'Unsafe output root'); files=[]
    for f in sorted(out.rglob('*')):
        require(not f.is_symlink(),f'Output symlink unsupported: {f}')
        if f.is_file(): files.append(f)
    require(files,'No package output'); return files

def empty_output(path, *, create=True):
    """Check emptiness; only create directories owned by the runner."""
    require(not path.is_symlink(), f'Output path is a symlink: {path}')
    if path.exists():
        require(path.is_dir() and not any(path.iterdir()), f'Output directory is not empty: {path}; use a clean checkout, never reuse old builds')
    elif create: path.mkdir()

def package_kind(path):
    name=path.name.lower()
    return next((k for k in ('.tar.gz','.dmg','.exe','.deb') if name.endswith(k)),None)

def format_check(path):
    try: return _format_check(path)
    except (OSError,ValueError,UnicodeError,struct.error,EOFError,tarfile.TarError) as e: raise CIError(f'Invalid package format {path.name}: {e}') from e

def _format_check(path):
    """Portable structural screening; native verification and installation are separate gates."""
    k=package_kind(path); size=path.stat().st_size
    require(size>0 and k, f'Invalid package: {path}')
    with path.open('rb') as f:
        if k=='.dmg':
            require(size>512,'Truncated DMG'); f.seek(-512,2); trailer=f.read(512)
            require(trailer[:4]==b'koly' and struct.unpack_from('>I',trailer,8)[0]==512,'Invalid UDIF DMG trailer')
            off,length=struct.unpack_from('>QQ',trailer,24)
            require(length>0 and off+length<=size-512,'Invalid DMG data fork')
        elif k=='.exe':
            h=f.read(64); require(len(h)==64 and h[:2]==b'MZ','Invalid PE DOS header')
            off=struct.unpack_from('<I',h,60)[0]; require(64<=off<=size-24,'Invalid PE offset'); f.seek(off); h=f.read(24)
            require(h[:4]==b'PE\0\0','Invalid PE signature'); machine,sections=struct.unpack_from('<HH',h,4); opt=struct.unpack_from('<H',h,20)[0]
            require(machine in (0x14c,0x8664,0xaa64) and 1<=sections<=96 and opt>=96 and off+24+opt+40*sections<=size,'Invalid PE headers')
            require(f.read(2) in (b'\x0b\x01',b'\x0b\x02'),'Invalid PE optional header')
        elif k=='.deb':
            require(f.read(8)==b'!<arch>\n','Invalid Debian ar signature'); names=[]
            while f.tell()<size:
                h=f.read(60); require(len(h)==60 and h[58:]==b'`\n','Invalid ar member header')
                name=h[:16].decode('ascii').strip().rstrip('/'); n=int(h[48:58].decode('ascii').strip()); require(n>0 and f.tell()+n+n%2<=size,'Invalid ar member length')
                names.append(name)
                if name=='debian-binary': require(n==4 and f.read(n)==b'2.0\n','Invalid Debian package version')
                else: f.seek(n,1)
                if n%2: f.seek(1,1)
            require(len(names)>=3 and names[0]=='debian-binary' and re.fullmatch(r'control\.tar(?:\.(?:gz|xz|zst|bz2|lzma))?',names[1]) and re.fullmatch(r'data\.tar(?:\.(?:gz|xz|zst|bz2|lzma))?',names[2]),'Missing Debian control/data archive')
        elif k=='.tar.gz':
            require(f.read(2)==b'\x1f\x8b','Invalid gzip header')
            # No extraction here. Read all regular members and gzip stream to detect truncation.
            count=0; seen=set()
            with tarfile.open(path,'r:gz') as tf:
                for member in tf:
                    name=member.name.rstrip('/')
                    if name=='.' and member.isdir(): continue
                    if name.startswith('./'): name=name[2:]
                    require(name and not name.startswith('/') and '\\' not in name and ':' not in name and all(x not in ('','.','..') for x in name.split('/')),'Unsafe tar member')
                    require(name not in seen and (member.isfile() or member.isdir()),'Unsafe/duplicate tar member'); seen.add(name)
                    if member.isfile():
                        count+=1
                        with tf.extractfile(member) as src:
                            for _ in iter(lambda:src.read(1024*1024),b''): pass
            require(count>0,'Empty tar archive')
            with gzip.open(path,'rb') as src:
                for _ in iter(lambda:src.read(1024*1024),b''): pass
    return k

def mygo_files(out,target):
    require(out.is_dir() and not out.is_symlink(),'Unsafe output root')
    candidates=[f for f in out.rglob('*') if f.is_file() and not f.is_symlink() and not any(x.is_symlink() for x in f.parents if x!=out and out in x.parents)]
    if target.startswith('windows'):
        files=[f for f in candidates if f.suffix.lower()=='.exe' and ('setup' in f.name.lower() or 'installer' in f.name.lower())]
    else: files=[f for f in candidates if any(f.name.lower().endswith(k) for k in (['.dmg'] if target.startswith('macos') else ['.deb','.tar.gz']))]
    suffixes=['.dmg'] if target.startswith('macos') else ['.exe'] if target.startswith('windows') else ['.deb','.tar.gz']
    require(all(sum(package_kind(f)==k for f in files)==1 for k in suffixes),'Expected exactly one MyGo installer/archive per required format')
    return sorted(files)

def native_executable(exe,target):
    """The installer must yield an executable for the promised native architecture."""
    require(exe.is_file() and not exe.is_symlink() and exe.stat().st_size>0,'Installed executable missing')
    arch=TARGETS[target][2]
    with exe.open('rb') as f:
        h=f.read(64)
        if target.startswith('linux'):
            require(len(h)>=64 and h[:6]==b'\x7fELF\x02\x01' and struct.unpack_from('<H',h,18)[0]=={'amd64':62,'arm64':183}[arch],'Installed ELF architecture mismatch')
        elif target.startswith('windows'):
            format_check(exe); f.seek(struct.unpack_from('<I',h,60)[0]+4)
            require(struct.unpack('<H',f.read(2))[0]=={'amd64':0x8664,'arm64':0xaa64}[arch],'Installed PE architecture mismatch')
        else:
            require(len(h)>=32 and h[:4]==b'\xcf\xfa\xed\xfe' and struct.unpack_from('<I',h,4)[0]=={'amd64':0x01000007,'arm64':0x0100000c}[arch],'Installed Mach-O architecture mismatch (expected native thin binary)')

def smoke_launch(exe,home):
    native_executable(exe,native_target())
    token=secrets.token_hex(24); marker=home/'ready.json'; require(not marker.exists(),'Smoke marker already exists')
    env=os.environ.copy(); env.update(DEVKIT_SMOKE_TOKEN=token,DEVKIT_SMOKE_READY=str(marker),HOME=str(home),XDG_CONFIG_HOME=str(home/'config'),XDG_DATA_HOME=str(home/'data'),XDG_CACHE_HOME=str(home/'cache'))
    args=[str(exe),'--devkit-smoke-test']
    if platform.system()=='Linux': args=['xvfb-run','-a',*args]
    subprocess.run(args,cwd=home,env=env,check=True,timeout=120)
    require(marker.is_file() and not marker.is_symlink() and marker.stat().st_size<=4096,'App did not emit startup self-test evidence')
    require(json.loads(marker.read_text(encoding='utf-8'))=={'token':token,'status':'ready'},'Invalid startup self-test evidence')

def native_smoke(c,target,out,files):
    """Only run installers on dedicated hosted runners; never install on a developer's machine."""
    require(native_target()==target,'Smoke must run on native target')
    require(os.environ.get('GITHUB_ACTIONS')=='true' and os.environ.get('RUNNER_ENVIRONMENT')=='github-hosted','MyGo installs require a disposable GitHub-hosted runner')
    results=[]; slug=c['smoke']['linux_slug']
    for f in files:
        f=f.resolve(); kind=format_check(f); before=sha256(f); script_digest=None
        with tempfile.TemporaryDirectory(prefix='devkit-smoke-') as td:
            tmp=P(td); home=tmp/'home'; home.mkdir()
            if kind=='.dmg':
                run(['hdiutil','verify',str(f)]); mount=tmp/'mount'; mount.mkdir(); dest=tmp/'Applications'; dest.mkdir()
                run(['hdiutil','attach','-readonly','-nobrowse','-mountpoint',str(mount),str(f)])
                try:
                    apps=[p for p in mount.glob('*.app') if p.is_dir() and not p.is_symlink()]; require(len(apps)==1,'DMG must contain exactly one app bundle')
                    app=dest/apps[0].name; run(['ditto',str(apps[0]),str(app)])
                finally: run(['hdiutil','detach',str(mount)])
                with (app/'Contents/Info.plist').open('rb') as fp: name=plistlib.load(fp)['CFBundleExecutable']
                require(isinstance(name,str) and P(name).name==name and name not in ('.','..'),'Invalid app executable name'); exe=app/'Contents/MacOS'/name
                smoke_launch(exe,home)
            elif kind=='.exe':
                dest=tmp/'installed'; require(not dest.exists(),'Install destination already exists'); require(not any(ch.isspace() for ch in str(dest)),'NSIS silent destination must not contain whitespace in this runner')
                run([str(f),'/S','/D='+str(dest)]); exe=dest/c['smoke']['windows_executable']; smoke_launch(exe,home)
            elif kind=='.deb':
                run(['dpkg-deb','--info',str(f)]); run(['dpkg-deb','--contents',str(f)])
                pkg=subprocess.check_output(['dpkg-deb','-f',str(f),'Package'],text=True).strip(); arch=subprocess.check_output(['dpkg-deb','-f',str(f),'Architecture'],text=True).strip()
                require(pkg==slug and arch==TARGETS[target][2],'Debian package name/architecture mismatch')
                exe=P('/opt')/slug/slug; require(not exe.exists(),'Installed executable already exists on runner')
                run(['sudo','apt-get','install','-y',str(f)]); require(subprocess.check_output(['dpkg-query','-W','-f=${Status}',pkg],text=True).strip()=='install ok installed','Debian installation not registered')
                smoke_launch(exe,home)
            else:
                script=f.parent/'install.sh'; require(script.is_file() and not script.is_symlink(),'MyGo tar.gz requires companion install.sh')
                script_digest=sha256(script)
                env=os.environ.copy(); env.update(HOME=str(home),XDG_CONFIG_HOME=str(home/'config'),XDG_DATA_HOME=str(home/'data'),XDG_CACHE_HOME=str(home/'cache'))
                run(['sh',str(script),str(f)],env=env); exe=home/'.local'/(slug+'.app')/slug; smoke_launch(exe,home)
        require(sha256(f)==before,'Installer changed during smoke test')
        result={'path':f.relative_to(out.resolve()).as_posix(),'sha256':before,'format':kind,'install':'passed','launch':'passed'}
        if script_digest is not None:
            require(sha256(script)==script_digest,'Install script changed during smoke test'); result['install_script_sha256']=script_digest
        results.append(result)
    return results

def verify_smoke(c,target,entries,results):
    if c['profile']!='mygo-native': return
    require(isinstance(results,list) and all(isinstance(x,dict) for x in results),'Missing native install/start evidence')
    packages=[e for e in entries if package_kind(P(e['path'])) in expected_suffixes(c,target)]
    require(len(packages)==len(expected_suffixes(c,target)) and len(results)==len(packages),'Missing/duplicate native smoke evidence')
    require(sorted(package_kind(P(e['path'])) for e in packages)==sorted(expected_suffixes(c,target)),'Required package formats mismatch')
    require(len(entries)==len(packages)+(1 if target.startswith('linux') else 0),'Unexpected unverified MyGo artifact')
    for e in packages:
        want={'path':e['path'],'sha256':e['sha256'],'format':package_kind(P(e['path'])),'install':'passed','launch':'passed'}
        if want['format']=='.tar.gz':
            script=(P(e['path']).parent/'install.sh').as_posix(); matches=[x for x in entries if x['path']==script]; require(len(matches)==1,'Missing companion install.sh'); want['install_script_sha256']=matches[0]['sha256']
        require(want in results,'Native smoke evidence does not match package')

def package(c,target,commit,attempt,out,art,smoke_results=None):
    if c['profile']=='mygo-native':
        files=mygo_files(out,target)
        for f in files: format_check(f)
        if target.startswith('linux'):
            script=next(f for f in files if package_kind(f)=='.tar.gz').parent/'install.sh'
            require(script.is_file() and not script.is_symlink(),'Missing companion install.sh'); files.append(script)
    else: files=output_files(out)
    require(files,'No distributable package files')
    require(all(any(f.name.lower().endswith(s) for f in files) for s in expected_suffixes(c,target)),'Required package format missing')
    entries=[]
    for f in sorted(files):
        require(f.stat().st_size>0,f'Empty output: {f}')
        entries.append({'path':f.relative_to(out).as_posix(),'size':f.stat().st_size,'sha256':sha256(f)})
    verify_smoke(c,target,entries,smoke_results)
    artifact=f'devkit-{target}-{commit}-{attempt}'; art.mkdir(parents=True,exist_ok=False)
    archive=art/(artifact+'.zip')
    with zipfile.ZipFile(archive,'w',zipfile.ZIP_DEFLATED,compresslevel=6) as z:
        for f,e in zip(sorted(files),entries):
            require(sha256(f)==e['sha256'],'Output changed after validation'); z.write(f,e['path'])
    manifest={'schema':2,'commit':commit,'attempt':attempt,'target':target,'profile':c['profile'],'native':native_target(),'archive':archive.name,'sha256':sha256(archive),'files':entries,'checks':'passed','smoke':smoke_results if c['profile']=='mygo-native' else []}
    (art/'manifest.json').write_text(json.dumps(manifest,indent=2)+'\n',encoding='utf-8')
    print('PACKAGED',artifact,flush=True)

def main():
    target=sys.argv[1]; c=validate(json.loads(P(CONFIG).read_text(encoding='utf-8')))
    require(target in c['targets'] and native_target()==target,'Runner OS/architecture mismatch; cross compilation is not a native test')
    commit=os.environ['GITHUB_SHA']; attempt=int(os.environ['GITHUB_RUN_ATTEMPT']); require(SHA.fullmatch(commit) and attempt>=1,'Bad GitHub identity')
    require(subprocess.check_output(['git','rev-parse','HEAD'],text=True).strip()==commit,'Wrong checkout')
    out=P('.devkit-ci-output'); art=P('.devkit-ci-artifact'); require(not out.exists() and not out.is_symlink() and not art.exists() and not art.is_symlink(),'Output directories must not preexist'); out.mkdir()
    p=c['profile']; env=os.environ.copy()
    if p in ('mygo-native','go-cli'):
        _,goos,arch=TARGETS[target]
        require(subprocess.check_output(['go','env','GOOS','GOARCH'],text=True).split()==[goos,arch],'Go target is not native runner architecture')
        if p=='go-cli':
            require(subprocess.check_output(['go','list','-f','{{.Name}}',c.get('go_package','.')],text=True).strip()=='main','go-cli requires a main package')
        run(['go','mod','download']); run(['go','vet','./...']); run(['go','test','-count=1','./...'])
        for a in c.get('extra_checks',[]): run(a)
        empty_output(out)
        if p=='mygo-native':
            _,goos,arch=TARGETS[target]
            # Keep unsigned/notarization-free CI; project-configured signing may need separate setup.
            run(['go','tool','mygo','build','-platform',goos+'/'+arch,'-skip-notarize','-o',str(out)])
        else:
            name=c['name']+('.exe' if target.startswith('windows') else '')
            run(['go','build','-trimpath','-o',str(out/name),c.get('go_package','.')])
            require((out/name).is_file() and (out/name).stat().st_size>0,'Go executable missing')
    elif p=='python-package':
        run([sys.executable,'-m','pip','install','build','pytest']); run([sys.executable,'-m','pip','install','.']); run([sys.executable,'-m','pytest'])
        for a in c.get('extra_checks',[]): run(a)
        empty_output(out)
        run([sys.executable,'-m','build','--wheel','--outdir',str(out)])
    elif p=='node-web':
        run(['npm','ci']); run(['npm','test']);
        for a in c.get('extra_checks',[]): run(a)
        empty_output(out); empty_output(P('dist'), create=False)
        run(['npm','run','build'])
        require(P('dist').is_dir() and not P('dist').is_symlink(),'node-web expects fresh dist/; use custom otherwise')
        output_files(P('dist')); empty_output(out); shutil.copytree('dist',out,dirs_exist_ok=True)
    else:
        for a in c['setup']+c['checks']+c.get('extra_checks',[]): run(a,env=env)
        empty_output(out)
        for a in c['build']: run(a,env=env)
    require(subprocess.check_output(['git','rev-parse','HEAD'],text=True).strip()==commit,'Build changed commit')
    require(not subprocess.check_output(['git','status','--porcelain','--untracked-files=no'],text=True).strip(),'Build changed tracked source files')
    smoke=native_smoke(c,target,out,mygo_files(out,target)) if p=='mygo-native' else None
    require(subprocess.check_output(['git','rev-parse','HEAD'],text=True).strip()==commit and not subprocess.check_output(['git','status','--porcelain','--untracked-files=no'],text=True).strip(),'Smoke changed tracked source files')
    package(c,target,commit,attempt,out,art,smoke)

if __name__=='__main__':
    try: main()
    except (CIError,KeyError,IndexError,ValueError,OSError,tarfile.TarError,struct.error,EOFError,subprocess.SubprocessError) as e: print('CI:',e,file=sys.stderr); sys.exit(1)
