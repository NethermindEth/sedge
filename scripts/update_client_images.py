#!/usr/bin/env python3
"""Updates configs/client_images.yaml to the newest stable tag of each image.

Only tags with the same format as the pinned one are considered: same prefix ("v", "multiarch-v",
"taiko-alethia-client-v", ...) and no suffix other than a commit hash, when the pinned tag has one.
"""
import os
import platform
import re
import subprocess
import sys
import tarfile
import tempfile
from urllib.request import urlretrieve

YAML_FILE = os.path.join(os.path.dirname(__file__), '..', 'configs', 'client_images.yaml')

TAG = re.compile(r'(?P<prefix>.*?)(?P<version>\d+(?:\.\d+)+)(?P<hash>-[0-9a-f]{7,40})?')
IMAGE = re.compile(r'((\w+):\n\s+name:\s+(\S+)\n\s+version:\s+)(\S+)')

# Clients that must stay on the pinned tag
SKIP = {
    'opgeth': 'end of support, newer releases are library only',
    'opnethermind': 'Nethermind releases after 2.3.0 do not include OP Stack support',
}


def download_crane(directory):
    """Downloads the crane executable for the current platform."""
    arch = {'x86_64': 'x86_64', 'amd64': 'x86_64', 'arm64': 'arm64', 'aarch64': 'arm64'}[platform.machine().lower()]
    url = ('https://github.com/google/go-containerregistry/releases/latest/download/'
           f'go-containerregistry_{platform.system()}_{arch}.tar.gz')
    archive = os.path.join(directory, 'crane.tar.gz')
    urlretrieve(url, archive)
    with tarfile.open(archive) as tar:
        tar.extract('crane', directory)
    return os.path.join(directory, 'crane')


def parse(tag):
    """Returns the format of the tag and its version, or None if it isn't a stable release tag."""
    match = TAG.fullmatch(tag)
    if match is None:
        return None
    version = tuple(int(part) for part in match['version'].split('.'))
    return (match['prefix'], len(version), match['hash'] is not None), version


def newest_tag(tags, current):
    """Returns the newest tag with the format of the current one."""
    tag_format, version = parse(current)
    newest = current
    for tag in tags:
        parsed = parse(tag)
        if parsed and parsed[0] == tag_format and parsed[1] > version:
            newest, version = tag, parsed[1]
    return newest


def main():
    with open(YAML_FILE) as f:
        content = f.read()

    updates = {}
    failed = False
    with tempfile.TemporaryDirectory() as directory:
        crane = download_crane(directory)
        for client in sorted({m[2] for m in IMAGE.finditer(content)} & SKIP.keys()):
            print(f'[{client}] skipped: {SKIP[client]}')
        for image, current in sorted({(m[3], m[4]) for m in IMAGE.finditer(content) if m[2] not in SKIP}):
            if parse(current) is None:
                print(f'[{image}] skipped: {current} is not a release tag')
                continue
            result = subprocess.run([crane, 'ls', image], capture_output=True, text=True)
            if result.returncode != 0:
                print(f'[{image}] failed to list tags: {result.stderr.strip()}', file=sys.stderr)
                failed = True
                continue
            updates[image, current] = newest_tag(result.stdout.split(), current)
            print(f'[{image}] {current} -> {updates[image, current]}')

    with open(YAML_FILE, 'w') as f:
        f.write(IMAGE.sub(lambda m: m[1] + (m[4] if m[2] in SKIP else updates.get((m[3], m[4]), m[4])), content))
    sys.exit(failed)


if __name__ == '__main__':
    main()
