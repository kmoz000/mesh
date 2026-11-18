#!/usr/bin/env python3
"""Package original vendor IPKs without running scripts or changing licenses.

Local integration candidate only: architecture/kernel dependencies are recorded,
not treated as sufficient proof of firmware ABI compatibility.
"""
import argparse
import hashlib
import io
import json
from pathlib import Path
import tarfile

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument('--packages', type=Path, required=True)
parser.add_argument('--userspace', type=Path, required=True)
parser.add_argument('--output', type=Path, required=True)
parser.add_argument('--profile', required=True, help='Specific firmware/profile label')
args = parser.parse_args()
packages = sorted(args.packages.glob('*.ipk'))
if not packages:
    parser.error('no IPKs found')
if not args.userspace.is_file():
    parser.error('userspace release archive missing')
manifest = {'product': 'WantasticMesh', 'profile': args.profile,
            'status': 'integration-candidate-not-device-validated',
            'userspace_license': 'GPL-3.0-only', 'vendor_license': 'original terms retained',
            'automatic_driver_install': False, 'packages': []}
for path in packages:
    data = path.read_bytes()
    with tarfile.open(fileobj=io.BytesIO(data), mode='r:*') as outer:
        controls = [m for m in outer.getmembers() if Path(m.name).name == 'control.tar.gz' and m.isfile()]
        if len(controls) != 1:
            raise ValueError(f'{path.name}: expected one control archive')
        control_data = outer.extractfile(controls[0]).read()
    with tarfile.open(fileobj=io.BytesIO(control_data), mode='r:gz') as control:
        members = [m for m in control.getmembers() if Path(m.name).name == 'control' and m.isfile()]
        if len(members) != 1:
            raise ValueError(f'{path.name}: expected one package control file')
        metadata = control.extractfile(members[0]).read().decode('utf-8', errors='replace')
    manifest['packages'].append({'file': path.name, 'sha256': hashlib.sha256(data).hexdigest(),
                                 'control': metadata})
manifest['userspace'] = {'file': args.userspace.name,
                        'sha256': hashlib.sha256(args.userspace.read_bytes()).hexdigest()}
args.output.parent.mkdir(parents=True, exist_ok=True)
manifest_bytes = (json.dumps(manifest, indent=2) + '\n').encode()
with tarfile.open(args.output, 'w:gz') as bundle:
    for path in packages:
        bundle.add(path, arcname='vendor/' + path.name, recursive=False)
    bundle.add(args.userspace, arcname='userspace/' + args.userspace.name, recursive=False)
    info = tarfile.TarInfo('MANIFEST.json')
    info.size = len(manifest_bytes)
    bundle.addfile(info, io.BytesIO(manifest_bytes))
args.output.with_suffix('.manifest.json').write_bytes(manifest_bytes)
args.output.with_suffix('.sha256').write_text(hashlib.sha256(args.output.read_bytes()).hexdigest() + '  ' + args.output.name + '\n')
print(f'Created {args.output}; {len(packages)} unchanged vendor packages; no install scripts executed')
