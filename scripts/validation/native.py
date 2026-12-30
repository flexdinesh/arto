"""Select the native Linux container platform, also for dev shell tasks."""
import platform
import subprocess
import sys


def linux_platform(machine):
    if machine in ('arm64', 'aarch64'):
        return 'linux/arm64'
    if machine in ('x86_64', 'amd64'):
        return 'linux/amd64'
    raise ValueError(f'Unsupported architecture {machine!r}. Arto requires amd64 or arm64.')


def host_platform():
    machine = platform.machine()
    if sys.platform == 'darwin' and machine == 'x86_64':
        translated = subprocess.run(['sysctl', '-in', 'sysctl.proc_translated'],
                                    capture_output=True, text=True)
        if translated.stdout.strip() == '1':
            raise ValueError('Run Arto with native arm64 Python outside Rosetta.')
    return linux_platform(machine)


DOCKER_INFO = ['docker', 'info', '--format', '{{.OSType}}/{{.Architecture}}']


def check_daemon(expected, daemon):
    system, _, machine = daemon.strip().partition('/')
    if system != 'linux' or linux_platform(machine) != expected:
        raise ValueError(f'Docker reports {daemon.strip()!r}. Select a native {expected} Docker engine.')


if __name__ == '__main__':
    try:
        target = host_platform()
        check_daemon(target, subprocess.check_output(DOCKER_INFO, text=True))
        print(target)
    except (ValueError, OSError, subprocess.CalledProcessError) as error:
        sys.exit(str(error))
