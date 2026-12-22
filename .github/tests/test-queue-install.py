#!/usr/bin/env python3
"""Exercise the standalone shell installers without a network or service manager."""
import hashlib
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]
PUBLIC = ROOT / 'install.sh'
NATIVE = ROOT / 'deploy/native/install.sh'
VERSION = '4.1.56'
REV = 'ab12def'


def executable(path, body):
    path.write_text('#!/bin/sh\nset -eu\n' + body + '\n')
    path.chmod(0o755)


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


@unittest.skipUnless(sys.platform in ('darwin', 'linux'), 'native queue platforms')
class QueueInstallation(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory(prefix='queue-installer-', dir='/tmp')
        self.addCleanup(tmp.cleanup)
        self.base = Path(tmp.name).resolve()
        self.root = self.base / 'custom root'
        self.install = self.root / 'master/bin'
        self.install.mkdir(parents=True)
        self.metadata = self.install / 'install.tsv'
        self.queue = self.install / 'oss-transfer-queue'
        self.cli = self.base / 'shared CLI/oss-transfer-cli'
        self.cli.parent.mkdir()
        self.bundle = self.base / 'payload'
        self.bundle.mkdir()
        self.marker = self.base / 'unexpected'
        tools = self.base / 'tools'
        tools.mkdir()
        self.env = dict(HOME=str(self.base), TMPDIR=str(self.base), PATH=f'{tools}:/usr/bin:/bin:/usr/sbin:/sbin',
                        UNEXPECTED=str(self.marker), PAYLOAD=str(self.bundle))
        self.flags = ['--user'] if sys.platform == 'darwin' else []
        for name in ('systemctl', 'launchctl', 'sudo', 'curl', 'docker'):
            executable(tools / name, 'echo "$0" >> "$UNEXPECTED"; exit 91')
        if not self.flags:
            executable(tools / 'id', 'echo 0')
        executable(tools / 'uname', 'case "$1" in -s) echo ' + os.uname().sysname + ';; -m) echo x86_64;; esac')
        executable(self.install / 'oss-transfer-master',
                   f'''[ "$*" = --version ] && echo "oss-transfer-master {VERSION} ({REV}, built now)"''')
        executable(self.cli, r'''case "$1" in
  --version) echo '{"version":"4.1.56","commit":"ab12def"}';;
  queue) [ -n "${OSS_TRANSFER_MASTER_SERVER:-}" ]; [ "$2" = export ]; [ ! -e "$3" ]; cp -R "$PAYLOAD" "$3";;
  *) exit 3;;
esac''')
        self.metadata.write_text(f'role\tmaster\nserviceName\tcustom\nversion\t{VERSION}\ncliPath\t{self.cli}\n')
        self.metadata.chmod(0o600)
        self.driver = self.bundle / self.queue.name
        executable(self.driver, f'''[ "$*" = --version ] && echo "oss-transfer-queue {VERSION} ({REV}) now"''')
        self.identity = self.bundle / 'VERSION'
        self.identity.write_text(f'Version: {VERSION}\nCommit: {REV}\nPlatform: {sys.platform}/amd64\n')
        self.sums()

    def sums(self):
        (self.bundle / 'SHA256SUMS').write_text(
            ''.join(f'{digest(p)}  {p.name}\n' for p in (self.identity, self.driver)))

    def invoke(self, *extra, script=PUBLIC, ok=True, menu=False):
        source = script.read_text()
        if menu:
            (self.base / 'choice').write_text('4\n')
            source = source.replace('/dev/tty', '"$HOME/choice"')
        args = ['bash', '-s', '--', '--lang', 'zh', '--root-dir', self.root, *self.flags]
        if not menu:
            args += ['--install-queue']
        result = subprocess.run([*args, *extra], input=source, env=self.env, cwd=self.base,
                                text=True, capture_output=True, timeout=60)
        self.assertEqual(result.returncode == 0, ok, result.stderr)
        self.assertFalse(self.marker.exists(), 'unexpected network, service or program invocation')
        self.assertFalse(list(self.install.glob('.queue.*')))
        self.assertFalse(list(self.base.glob('oss-transfer-maintenance.*')))
        return result

    def test_offline_menu_and_repeat_leave_program_and_record_in_place(self):
        original = self.metadata.read_text()
        result = self.invoke(menu=True)
        self.assertIn('4 补装队列组件', result.stderr)
        self.assertIn('无需重启', result.stdout)
        self.assertEqual(digest(self.queue), digest(self.driver))
        self.assertEqual(self.queue.stat().st_mode & 0o777, 0o755)
        self.assertEqual(self.metadata.read_text(), original + 'queueSHA256\t' + digest(self.driver) + '\n')
        before = [(p.stat().st_ino, digest(p)) for p in (self.queue, self.metadata)]
        for script in (NATIVE, PUBLIC):
            self.assertIn('已安装', self.invoke('--service-name', 'custom', '--yes', script=script).stdout)
            self.assertEqual(before, [(p.stat().st_ino, digest(p)) for p in (self.queue, self.metadata)])
        self.queue.unlink()
        self.invoke('--install-dir', self.install)
        self.assertEqual(digest(self.queue), digest(self.driver))
        self.assertEqual(self.metadata.read_text().count('queueSHA256'), 1)

    def test_legacy_layout_and_explicit_cli(self):
        self.install.rename(self.root / 'old')
        self.install.parent.rmdir()
        (self.root / 'old').rename(self.install.parent)
        other = self.base / 'oss-transfer-cli'
        self.cli.rename(other)
        self.invoke(ok=False)
        self.invoke('--cli-path', other)
        self.assertEqual(digest(self.queue.parent.parent / self.queue.name), digest(self.driver))

    def test_wrong_target_or_conflicting_actions_never_install(self):
        initial = digest(self.metadata)
        for args in (['--uninstall'], ['--upgrade'], ['--role', 'agent'], ['--force'],
                     ['--service-name', 'another'], ['--package-dir', self.bundle]):
            for script in (NATIVE, PUBLIC):
                with self.subTest(args=args, script=script):
                    self.invoke(*args, script=script, ok=False)
        self.invoke('--with-agent', ok=False)
        self.assertEqual(digest(self.metadata), initial)
        self.metadata.write_text(self.metadata.read_text().replace('master', 'agent'))
        self.invoke('--install-dir', self.install, ok=False)
        self.assertFalse(self.queue.exists())

    def test_multiple_masters_require_selection(self):
        (self.root / 'master/install.tsv').write_text('role\tmaster\nserviceName\tother\n')
        self.assertIn('多个 Master', self.invoke(ok=False).stderr)
        self.assertFalse(self.queue.exists())
        self.invoke('--service-name', 'custom')
        self.assertTrue(self.queue.exists())

    def test_untrusted_files_and_symlinks_are_never_executed_or_replaced(self):
        original = digest(self.metadata)
        self.queue.symlink_to(self.driver)
        self.invoke(ok=False)
        self.assertTrue(self.queue.is_symlink())
        self.queue.unlink()
        executable(self.queue, 'touch "$UNEXPECTED"')
        unknown = digest(self.queue)
        self.invoke(ok=False)
        self.assertEqual(digest(self.queue), unknown)
        self.queue.unlink()
        self.cli.chmod(0o777)
        self.invoke(ok=False)
        self.assertEqual(digest(self.metadata), original)
        self.assertFalse(self.queue.exists())

    def test_failed_record_update_restores_previous_state(self):
        executable(self.base / 'tools/mv',
                   'case "$3" in */install.tsv) exit 1;; esac\nexec /bin/mv "$@"')
        for previous in (False, True):
            if previous:
                executable(self.queue, 'echo previous')
                with self.metadata.open('a') as record:
                    record.write('queueSHA256\t' + digest(self.queue) + '\n')
                old = digest(self.queue)
            original = digest(self.metadata)
            self.assertIn('无法更新队列安装记录', self.invoke(ok=False).stderr)
            self.assertEqual(digest(self.metadata), original)
            if previous:
                self.assertEqual(digest(self.queue), old)
            else:
                self.assertFalse(self.queue.exists())

    def test_unsupported_architecture_and_older_release_do_not_export(self):
        executable(self.cli, 'touch "$UNEXPECTED"')
        original = self.metadata.read_text()
        self.metadata.write_text(original.replace(VERSION, '4.1.50'))
        self.assertIn('正式包', self.invoke(ok=False).stderr)
        self.metadata.write_text(original)
        executable(self.base / 'tools/uname', 'case "$1" in -s) echo ' + os.uname().sysname + ';; -m) echo riscv64;; esac')
        self.assertIn('正式包', self.invoke(ok=False).stderr)
        self.assertFalse(self.queue.exists())

    def test_corruption_and_build_mismatches_fail_before_publication(self):
        original = digest(self.metadata)
        executable(self.driver, 'touch "$UNEXPECTED"')
        self.assertIn('校验失败', self.invoke(ok=False).stderr)
        executable(self.driver, 'echo "oss-transfer-queue 4.1.56 (other) now"')
        self.sums()
        self.assertIn('不符', self.invoke(ok=False).stderr)
        self.identity.write_text(self.identity.read_text().replace('amd64', 'arm64'))
        executable(self.driver, 'touch "$UNEXPECTED"')
        self.sums()
        self.assertIn('不符', self.invoke(ok=False).stderr)
        self.assertEqual(digest(self.metadata), original)
        self.assertFalse(self.queue.exists())


if __name__ == '__main__':
    unittest.main()
