#!/usr/bin/env python3
"""Checks that the client images accept the flags set by the templates.

Generates setups with sedge and starts every service alone, with its real image and command, for a
few seconds. A service fails if it rejects its flags, or if it exits for any reason other than not
reaching the rest of the setup or having no validator keys. Nothing is synced.

Usage: scripts/check_client_flags.py [--sedge build/sedge] [--seconds 30] [GROUP ...]
"""
import argparse
import concurrent.futures
import json
import os
import re
import subprocess
import sys
import tempfile
import time
import uuid

FEE_RECIPIENT = '0x0000000000000000000000000000000000000001'


def full_node(execution, consensus, network='hoodi'):
    return ['full-node', '-n', network, '-e', execution, '-c', consensus, '-v', consensus]


def l2_node(kind, network, flag, client):
    return [kind, '-n', network, '-e', 'geth', '-c', 'lighthouse', flag, client]


GROUPS = {
    'l1': [
        full_node('geth', 'lighthouse'),
        full_node('besu', 'teku'),
        full_node('erigon', 'prysm'),
        full_node('reth', 'lodestar'),
        full_node('nethermind', 'nimbus'),
        full_node('nethermind', 'nimbus', 'chiado'),
    ],
    'optimism': [
        l2_node('op-full-node', 'sepolia', '--op-execution', 'op-geth'),
        l2_node('op-full-node', 'sepolia', '--op-execution', 'op-reth'),
        l2_node('op-full-node', 'sepolia', '--op-execution', 'op-nethermind'),
    ],
    'taiko': [
        l2_node('taiko-full-node', 'hoodi', '--l2-execution', 'taiko-geth'),
        l2_node('taiko-full-node', 'hoodi', '--l2-execution', 'taiko-nethermind'),
        l2_node('taiko-full-node', 'hoodi', '--l2-execution', 'alethia-reth'),
        l2_node('taiko-full-node', 'mainnet', '--l2-execution', 'alethia-reth'),
    ],
    'arbitrum': [
        ['arb-full-node', '-n', 'mainnet', '-e', 'geth', '-c', 'lighthouse'],
    ],
}

FLAG_ERROR = re.compile(
    r'(unknown|unrecognized|unexpected|unmatched|undefined|invalid) (option|flag|argument|command|value|param)|'
    r'flag provided but not defined|flag needs an argument|incorrect usage|invalid entries found|'
    r'(cannot|could not|failed to) parse (flag|option|argument|command)|required option|missing required',
    re.IGNORECASE)
# Includes unreachable public checkpoint servers and validators without keys
UNREACHABLE = re.compile(
    r'no such host|name or service not known|name resolution|resolve|lookup|connection refused|no route to host|'
    r'dial tcp|ENOTFOUND|ECONNREFUSED|(unable|failed) to (connect|fetch|download)|could not connect|'
    r'client error \(connect\)|dns error|no local keystores',
    re.IGNORECASE)
ANSI = re.compile(r'\x1b\[[0-9;]*m')


def docker(*args, check=True):
    result = subprocess.run(['docker', *args], stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True,
                            errors='replace')
    if check and result.returncode != 0:
        raise RuntimeError(f'docker {args[0]}: {result.stdout.strip()[-1000:]}')
    return result.stdout


def generate(sedge, args, path):
    """Generates a setup and returns its services."""
    result = subprocess.run([sedge, 'generate', '--logging', 'none', '-p', path, *args, '--fee-recipient',
                             FEE_RECIPIENT], stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
    if result.returncode != 0:
        raise RuntimeError(f'sedge generate {" ".join(args)}:\n{result.stdout[-2000:]}')
    config = subprocess.run(['docker', 'compose', '-f', f'{path}/docker-compose.yml', '--env-file', f'{path}/.env',
                             'config', '--format', 'json'], check=True, capture_output=True, text=True).stdout
    return json.loads(config)['services']


def run_args(service):
    """Returns the docker run arguments of a service: its data directories become empty tmpfs mounts."""
    args = []
    if service.get('user'):
        args += ['--user', service['user']]
    for key, value in (service.get('environment') or {}).items():
        args += ['--env', f'{key}={value or ""}']
    for volume in service.get('volumes') or []:
        if volume['type'] == 'bind' and os.path.isfile(volume['source']):
            args += ['--volume', f'{volume["source"]}:{volume["target"]}:ro']
        else:
            args += ['--tmpfs', f'{volume["target"]}:exec,mode=1777']
    entrypoint = service.get('entrypoint') or []
    if entrypoint:
        args += ['--entrypoint', entrypoint[0]]
    return [*args, service['image'], *entrypoint[1:], *(service.get('command') or [])]


def check(name, args, seconds):
    """Runs a service and returns whether it passed, a summary and its logs."""
    container = f'sedge-flags-{uuid.uuid4().hex[:12]}'
    try:
        docker('run', '--detach', '--name', container, *args)
        deadline = time.monotonic() + seconds
        running = True
        while running and time.monotonic() < deadline:
            time.sleep(1)
            running = docker('inspect', '-f', '{{.State.Running}}', container).strip() == 'true'
        exit_code = docker('inspect', '-f', '{{.State.ExitCode}}', container).strip()
        logs = ANSI.sub('', docker('logs', container))
    except RuntimeError as err:
        return name, False, 'not started', str(err)
    finally:
        docker('rm', '--force', '--volumes', container, check=False)

    rejected = FLAG_ERROR.search(logs)
    if rejected and not running:
        return name, False, f'flags rejected: {rejected[0]}', logs
    if running or exit_code == '0':
        return name, True, 'running' if running else 'exited 0', logs
    if UNREACHABLE.search(logs):
        return name, True, f'exited {exit_code}, setup not reachable', logs
    return name, False, f'exited {exit_code}', logs


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument('--sedge', default='build/sedge', help='sedge binary')
    parser.add_argument('--seconds', type=int, default=30, help='how long each service runs')
    parser.add_argument('--jobs', type=int, default=4, help='services running at the same time')
    parser.add_argument('groups', nargs='*', metavar='GROUP', help=f'any of {", ".join(GROUPS)}; default: all')
    options = parser.parse_args()
    unknown = set(options.groups) - set(GROUPS)
    if unknown:
        parser.error(f'unknown groups: {", ".join(sorted(unknown))}')

    with tempfile.TemporaryDirectory() as directory:
        jobs = {}
        for group in options.groups or GROUPS:
            for index, args in enumerate(GROUPS[group]):
                path = os.path.join(directory, f'{group}-{index}')
                for service_name, service in generate(os.path.abspath(options.sedge), args, path).items():
                    command = run_args(service)
                    # Setups share services, which only differ in the path of their files
                    key = json.dumps(command).replace(path, '')
                    jobs.setdefault(key, (f'{" ".join(args)} / {service_name}', command))

        with concurrent.futures.ThreadPoolExecutor(options.jobs) as executor:
            results = list(executor.map(lambda job: check(*job, options.seconds), jobs.values()))

    failures = [result for result in results if not result[1]]
    for name, passed, summary, _ in results:
        print(f'{"PASS" if passed else "FAIL"}  {name}: {summary}')
    for name, _, summary, logs in failures:
        print(f'\n===== {name}: {summary}\n' + '\n'.join(logs.splitlines()[-40:]))
    sys.exit(bool(failures))


if __name__ == '__main__':
    main()
