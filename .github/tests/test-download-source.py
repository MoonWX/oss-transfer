#!/usr/bin/env python3
"""Check GitHub metadata parsing and archive verification before installation."""
import hashlib
import io
import json
import os
import shutil
from pathlib import Path
import subprocess
import sys
import tarfile
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[2]
HELPER = ROOT / "deploy/native/download-source.sh"
ARCHIVE = "oss-transfer-linux-amd64.tar.gz"
PREFIX = "oss-transfer-linux-amd64/"
TAG = "v4.1.5"
COMMIT = "a" * 40
API = "https://api.github.com/repos/MoonWX/oss-transfer/releases/latest"
ASSET_URL = f"https://github.com/MoonWX/oss-transfer/releases/download/{TAG}/{ARCHIVE}"
INSTALLER_URL = f"https://raw.githubusercontent.com/MoonWX/oss-transfer/{COMMIT}/deploy/native/install.sh"


class DownloadSourceTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory(prefix="download-source-test-")
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        self.package = self.root / "package"
        self.package.mkdir()
        self.archive = self.root / ARCHIVE
        self.metadata = self.root / "release.json"
        self.installer = self.root / "install.sh"
        self.installer.write_text("#!/bin/bash\nexit 99\n")
        self.log = self.root / "requests.log"
        self.make_archive()
        self.release = self.make_release()
        self.metadata.write_text(json.dumps(self.release))
        shim = self.root / "bin"
        shim.mkdir()
        (shim / "curl").write_text('#!' + sys.executable + '\n' + """
import json, os, pathlib, shutil, sys
args=sys.argv[1:]
url=next(arg for arg in args if arg.startswith('https://'))
with open(os.environ['REQUEST_LOG'],'a') as log: log.write(url+'\\n')
mapping=json.loads(os.environ['DOWNLOAD_MAP'])
if url not in mapping: sys.exit(22)
source=pathlib.Path(mapping[url])
if source.stat().st_size > int(args[args.index('--max-filesize')+1]): sys.exit(63)
shutil.copyfile(source,args[args.index('-o')+1])
""")
        (shim / "curl").chmod(0o755)
        self.env = os.environ.copy()
        self.env["PATH"] = str(shim) + os.pathsep + self.env["PATH"]
        self.env["REQUEST_LOG"] = str(self.log)
        self.env["DOWNLOAD_MAP"] = json.dumps({
            API: str(self.metadata),
            f"https://api.github.com/repos/MoonWX/oss-transfer/releases/tags/{TAG}": str(self.metadata),
            ASSET_URL: str(self.archive), INSTALLER_URL: str(self.installer),
            INSTALLER_URL.replace("/deploy/native/install.sh", "/install.sh"): str(self.installer),
            INSTALLER_URL.replace("/install.sh", "/Install.ps1"): str(self.installer),
        })

    def make_archive(self, modification=None):
        version = (f"Version: {TAG[1:]}\nCommit: {COMMIT[:7]}\nFullCommit: {COMMIT}\n"
                   "BuildTime: 2026-10-15T00:00:00Z\nPlatform: linux/amd64\n").encode()
        payloads = {"VERSION": version}
        for role in ("master", "agent", "cli"):
            payloads[f"oss-transfer-{role}"] = f"#!/bin/sh\necho NEVER_EXECUTE_{role}\n".encode()
        payloads["SHA256SUMS"] = "".join(
            hashlib.sha256(value).hexdigest() + "  " + key + "\n"
            for key, value in payloads.items()
        ).encode()
        entries = [(PREFIX + name, value, None) for name, value in payloads.items()]
        if modification:
            entries = modification(entries)
        with tarfile.open(self.archive, "w:gz") as archive:
            for name, payload, kind in entries:
                item = tarfile.TarInfo(name)
                item.mode = 0o755
                if kind in ("symlink", "hardlink"):
                    item.type = tarfile.SYMTYPE if kind == "symlink" else tarfile.LNKTYPE
                    item.linkname = "/etc/passwd"
                    archive.addfile(item)
                else:
                    item.size = len(payload)
                    archive.addfile(item, io.BytesIO(payload))

    def make_release(self):
        return {"tag_name": TAG, "draft": False, "assets": [{
            "name": ARCHIVE, "digest": "sha256:" + hashlib.sha256(self.archive.read_bytes()).hexdigest(),
            "size": self.archive.stat().st_size, "browser_download_url": ASSET_URL,
        }]}

    def metadata_result(self, text):
        self.metadata.write_text(text)
        return subprocess.run(
            ["bash", "-c", 'source "$1"; transfer_github_metadata "$2" "$3"', "test", str(HELPER), str(self.metadata), ARCHIVE],
            capture_output=True, text=True,
        )

    def prepare(self, version="latest"):
        self.metadata.write_text(json.dumps(self.release))
        return subprocess.run(
            ["bash", "-c", 'set -euo pipefail; source "$1"; transfer_github_prepare "$2" linux amd64 "$3" || exit $?',
             "test", str(HELPER), version, str(self.package)],
            env=self.env, capture_output=True, text=True,
        )

    def assert_refused_before_installer(self, result):
        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertEqual(list(self.package.iterdir()), [])
        self.assertNotIn(INSTALLER_URL, self.log.read_text() if self.log.exists() else "")
        self.assertNotIn("NEVER_EXECUTE", result.stdout)

    def test_parser_accepts_reordered_compact_and_escaped_keys(self):
        reordered = {"body": {"assets": [self.release["assets"][0]], "tag_name": "v9.9.9"},
                     "assets": self.release["assets"], "draft": False, "tag_name": TAG}
        for text in (json.dumps(reordered), json.dumps(reordered, indent=3),
                     json.dumps(reordered).replace('"tag_name"', '"tag\\u005fname"')):
            with self.subTest(text=text[:50]):
                result = self.metadata_result(text)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(result.stdout.split("\t")[0], TAG)
                self.assertEqual(result.stdout.rstrip().split("\t")[-1], ASSET_URL)

    def test_parser_rejects_ambiguous_or_malformed_json(self):
        original = json.dumps(self.release)
        bad_inputs = [
            original + "{}", original[:-1], original.replace('"draft": false', '"draft": false, "draft": true'),
            original.replace('"tag_name":', '"tag_name": "v8.0.0", "tag\\u005fname":'),
            original.replace('"size": ', '"size": 0'),
            original.replace('"draft": false', '"draft": "false"'),
            original.replace('"sha256:', '"sha512:'),
            original.replace("https://github.com/MoonWX", "https://evil.example/MoonWX"),
            original.replace('"name":', '"name": "different", "name":'),
            original.replace('"assets":', '"body":'),
            original.replace('"assets": [', '"assets": [{"name":"irrelevant"},').replace('"digest": ', '"digest": null, "digest": '),
            original.replace('"tag_name": "v4.1.5"', '"tag_name": "v4.1.5\\n"'),
            original.replace('"tag_name": "v4.1.5"', '"tag_name": "v4.1.5\\q"'),
            original.replace('"assets": [', '"assets": [')[:-2] + ',]}',
        ]
        duplicate_asset = dict(self.release)
        duplicate_asset["assets"] = self.release["assets"] * 2
        bad_inputs.append(json.dumps(duplicate_asset))
        for text in bad_inputs:
            with self.subTest(text=text[:100]):
                result = self.metadata_result(text)
                self.assertNotEqual(result.returncode, 0, result.stdout)
                self.assertEqual(result.stdout, "")

    def test_prepare_produces_verified_package_and_commit_pinned_installer(self):
        result = self.prepare()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual({p.name for p in self.package.iterdir()}, {ARCHIVE, "manifest.tsv", "native-install.sh", "install.sh", "Install.ps1"})
        manifest = (self.package / "manifest.tsv").read_text()
        self.assertIn(f"version\t{TAG[1:]}\ncommit\t{COMMIT}\n", manifest)
        self.assertEqual(sum(line.startswith("file\t") for line in manifest.splitlines()), 3)
        self.assertIn("archive\tlinux\tamd64\t" + ARCHIVE, manifest)
        self.assertEqual((self.package / ARCHIVE).read_bytes(), self.archive.read_bytes())
        self.assertEqual(self.log.read_text().splitlines(), [API, ASSET_URL, INSTALLER_URL,
                         INSTALLER_URL.replace("/deploy/native/install.sh", "/install.sh"), INSTALLER_URL.replace("/install.sh", "/Install.ps1")])
        self.assertNotIn("NEVER_EXECUTE", result.stdout)

    def test_old_release_uses_legacy_installer_path_at_same_verified_commit(self):
        mapping = json.loads(self.env["DOWNLOAD_MAP"])
        legacy_url = INSTALLER_URL.replace("/deploy/native/", "/deploy/go/")
        mapping[legacy_url] = mapping.pop(INSTALLER_URL)
        self.env["DOWNLOAD_MAP"] = json.dumps(mapping)
        result = self.prepare()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.log.read_text().splitlines(), [API, ASSET_URL, INSTALLER_URL, legacy_url,
                         INSTALLER_URL.replace("/deploy/native/install.sh", "/install.sh"), INSTALLER_URL.replace("/install.sh", "/Install.ps1")])
        self.assertEqual((self.package / "native-install.sh").read_bytes(), self.installer.read_bytes())

    def test_missing_pinned_installers_fail_without_using_a_moving_branch(self):
        mapping = json.loads(self.env["DOWNLOAD_MAP"])
        del mapping[INSTALLER_URL]
        self.env["DOWNLOAD_MAP"] = json.dumps(mapping)
        result = self.prepare()
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(list(self.package.iterdir()), [])
        self.assertIn("Cannot fetch the versioned native installer", result.stderr)
        self.assertEqual(self.log.read_text().splitlines(), [API, ASSET_URL, INSTALLER_URL,
                         INSTALLER_URL.replace("/deploy/native/", "/deploy/go/")])

    def test_fixed_version_uses_tag_endpoint(self):
        result = self.prepare(TAG)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("/releases/tags/" + TAG, self.log.read_text().splitlines()[0])

    def test_wrong_api_digest_or_size_is_refused_before_extraction(self):
        for field, value in (("digest", "sha256:" + "0" * 64), ("size", self.archive.stat().st_size + 1),
                             ("size", self.archive.stat().st_size - 1)):
            with self.subTest(field=field, value=value):
                self.release = self.make_release()
                self.release["assets"][0][field] = value
                self.assert_refused_before_installer(self.prepare())

    def test_archive_duplicate_link_missing_and_wrong_identity_are_refused(self):
        cases = {
            "duplicate": lambda entries: entries + [entries[0]],
            "symlink": lambda entries: [(name, body, "symlink" if name.endswith("/VERSION") else kind) for name, body, kind in entries],
            "hardlink": lambda entries: [(name, body, "hardlink" if name.endswith("/oss-transfer-agent") else kind) for name, body, kind in entries],
            "missing": lambda entries: [item for item in entries if not item[0].endswith("/oss-transfer-cli")],
            "identity": lambda entries: [(name, body.replace(b"Platform: linux/amd64", b"Platform: linux/arm64") if name.endswith("/VERSION") else body, kind) for name, body, kind in entries],
            "inner_hash": lambda entries: [(name, body + b"corrupt" if name.endswith("/oss-transfer-master") else body, kind) for name, body, kind in entries],
            "metadata_duplicate": lambda entries: [(name, body + b"Version: 4.1.5\n" if name.endswith("/VERSION") else body, kind) for name, body, kind in entries],
        }
        for label, modify in cases.items():
            with self.subTest(label=label):
                self.make_archive(modify)
                self.release = self.make_release()
                self.assert_refused_before_installer(self.prepare())

    def test_unselected_paths_cannot_write_outside_staging(self):
        target = self.root / "escaped"
        self.make_archive(lambda entries: entries + [(str(target), b"must not be extracted", None),
                                                      ("../../escaped", b"must not be extracted", None)])
        self.release = self.make_release()
        result = self.prepare()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertFalse(target.exists())

    def public_installer(self, method):
        for name, body in {
            'uname': 'case "$1" in -s) echo Linux;; -m) echo x86_64;; esac',
            'id': 'echo 0',
            'docker': 'exit 1',
        }.items():
            path = self.root / 'bin' / name
            path.write_text('#!/bin/sh\n' + body + '\n')
            path.chmod(0o755)
        self.installer.write_text('#!/bin/bash\nprintf "PINNED_INSTALLER\\n"\nprintf "%s\\n" "$@"\nexit 99\n')
        self.metadata.write_text(json.dumps(self.release))
        return subprocess.run(
            ['bash', str(ROOT/'install.sh'), '--role', 'master', '--method', method,
             '--source', 'github', '--version', TAG, '--yes', '--no-deps',
             '--install-dir', str(self.root.resolve()/'service'), '--data-dir', str(self.root.resolve()/'data')],
            env=dict(self.env, TMPDIR=str(self.root.resolve())), text=True, capture_output=True,
        )

    def test_public_native_installer_executes_only_pinned_script_with_verified_package(self):
        result = self.public_installer('native')
        self.assertEqual(result.returncode, 99, result.stderr)
        self.assertIn('PINNED_INSTALLER\n', result.stdout)
        self.assertIn('--package-dir\n', result.stdout)
        self.assertNotIn('--release-url', result.stdout)
        self.assertNotIn('NEVER_EXECUTE', result.stdout)
        self.assertFalse(list(self.root.glob('oss-transfer-setup.*')))

    def test_public_native_installer_rejects_corrupt_package_before_running_script(self):
        self.release['assets'][0]['digest'] = 'sha256:' + '0'*64
        result = self.public_installer('native')
        self.assertNotEqual(result.returncode, 0)
        self.assertNotIn('PINNED_INSTALLER', result.stdout)
        self.assertNotIn(INSTALLER_URL, self.log.read_text())

    def local_prepare(self, source, *fallbacks):
        return subprocess.run(
            ["bash", "-c", 'set -euo pipefail; source "$1"; shift; transfer_local_prepare "$@" || exit $?',
             "test", str(HELPER), str(source), "linux", "amd64", str(self.package), *fallbacks],
            env=self.env, capture_output=True, text=True,
        )

    def test_local_archive_without_manifest_is_verified_offline(self):
        source = self.root / "copied"
        source.mkdir()
        shutil.copyfile(self.archive, source / ARCHIVE)
        (source / "install.sh").write_text("public installer\n")
        fallback = self.root / "embedded-native.sh"
        fallback.write_text("embedded native installer\n")
        result = self.local_prepare(source, "native-install.sh", str(fallback))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertFalse(self.log.exists(), "offline preparation made a request")
        self.assertEqual({p.name for p in self.package.iterdir()}, {ARCHIVE, "manifest.tsv", "native-install.sh", "install.sh"})
        manifest = (self.package / "manifest.tsv").read_text()
        self.assertIn(f"version\t{TAG[1:]}\ncommit\t{COMMIT}\n", manifest)
        self.assertEqual(sum(line.startswith("file\t") for line in manifest.splitlines()), 3)
        digest = hashlib.sha256(self.archive.read_bytes()).hexdigest()
        self.assertIn(f"archive\tlinux\tamd64\t{ARCHIVE}\t{digest}\t{self.archive.stat().st_size}\n", manifest)
        self.assertIn("asset\tnative-install.sh\t" + hashlib.sha256(b"embedded native installer\n").hexdigest(), manifest)

    def test_local_archive_with_wrong_inner_checksum_is_refused(self):
        self.make_archive(lambda entries: [(name, body + b"corrupt" if name.endswith("/oss-transfer-master") else body, kind)
                                           for name, body, kind in entries])
        source = self.root / "copied"
        source.mkdir()
        shutil.copyfile(self.archive, source / ARCHIVE)
        result = self.local_prepare(source)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("checksum mismatch", result.stderr)
        self.assertEqual(list(self.package.iterdir()), [])

    def test_missing_manifest_and_archive_lists_required_files(self):
        source = self.root / "empty"
        source.mkdir()
        for language, phrase in (("en", "Put install.sh"), ("zh", "请将同一版本的 install.sh")):
            result = subprocess.run(
                ["bash", "-c", 'source "$1"; shift; transfer_local_prepare "$@"', "test", str(HELPER),
                 str(source), "linux", "amd64", str(self.package)],
                env=dict(self.env, OSS_TRANSFER_INSTALL_LANG=language), capture_output=True, text=True)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn(phrase, result.stderr)
            for name in ("manifest.tsv", ARCHIVE, "install.sh"):
                self.assertIn(name, result.stderr)
            self.assertNotIn("native-install.sh", result.stderr)

    def test_install_script_embeds_the_current_native_installer(self):
        source = (ROOT / "install.sh").read_text()
        block = source.split("# BEGIN embedded native installer\n", 1)[1].split("# END embedded native installer\n", 1)[0]
        # The embedded installer can exceed Linux's limit for a single argument.
        result = subprocess.run(
            ["bash", "-s"],
            input=(block + "\ntransfer_embedded_native_installer\n").encode("utf-8"),
            capture_output=True,
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout, (ROOT / "deploy/native/install.sh").read_bytes())

    def test_embedded_windows_agent_installer_preserves_bom_and_contents(self):
        block = (ROOT / 'install.sh').read_text().split('# BEGIN embedded offline assets\n', 1)[1].split(
            '# END embedded offline assets\n', 1)[0]
        result = subprocess.run(['bash', '-s'], input=(block + '\ntransfer_embedded_windows_installer\n').encode(),
                                capture_output=True, check=True)
        self.assertEqual(result.stdout, (ROOT / 'deploy/native/Install.ps1').read_bytes())

    def offline_installer(self, bundle, *arguments, cwd=None):
        self.public_installer_shims()
        return subprocess.run(
            ['bash', str(bundle / 'install.sh'), '--role', 'master', '--yes', '--lang', 'en',
             '--install-dir', str(self.root.resolve()/'service'), '--data-dir', str(self.root.resolve()/'data'), *arguments],
            env=dict(self.env, TMPDIR=str(self.root.resolve())), text=True, capture_output=True, cwd=cwd or self.root,
        )

    def public_installer_shims(self):
        for name, body in {
            'uname': 'case "$1" in -s) echo Linux;; -m) echo x86_64;; esac',
            'id': 'echo 0',
            'docker': 'exit 1',
        }.items():
            path = self.root / 'bin' / name
            path.write_text('#!/bin/sh\n' + body + '\n')
            path.chmod(0o755)

    def test_one_script_and_archive_ignore_unsigned_neighboring_installers(self):
        bundle = self.root / 'bundle'
        bundle.mkdir()
        source = (ROOT / 'install.sh').read_text()
        native = (ROOT / 'deploy/native/install.sh').read_text()
        self.assertEqual(source.count(native), 1)
        # Exercise the real wrapper, stopping at the service boundary.
        probe = """#!/bin/bash
while [[ $# -gt 0 ]]; do
  if [[ "$1" == --package-dir ]]; then
    cd "$2" || exit 1
    cmp -s "$0" native-install.sh || exit 2
    cmp -s "$EXPECTED" Install.ps1 || exit 3
    test -f install.sh && test -s manifest.tsv || exit 4
    echo EMBEDDED_LOCAL
    exit 99
  fi
  shift
done
exit 5
"""
        (bundle / 'install.sh').write_text(source.replace(native, probe))
        shutil.copyfile(self.archive, bundle / ARCHIVE)
        self.env['EXPECTED'] = str(ROOT / 'deploy/native/Install.ps1')
        for extra in (False, True):
            if extra:
                (bundle / 'native-install.sh').write_text('#!/bin/bash\necho WRONG_INSTALLER\nexit 98\n')
                (bundle / 'Install.ps1').write_text('unverified installer')
            before = {f.name: f.read_bytes() for f in bundle.iterdir()}
            result = self.offline_installer(bundle)
            self.assertEqual(result.returncode, 99, result.stderr)
            self.assertIn('Using local release files (offline): ' + str(bundle.resolve()), result.stdout)
            self.assertIn('EMBEDDED_LOCAL', result.stdout)
            self.assertNotIn('WRONG_INSTALLER', result.stdout)
            self.assertNotIn('Download source', result.stdout)
            self.assertFalse(self.log.exists(), 'offline installation made a network request')
            self.assertEqual(before, {f.name: f.read_bytes() for f in bundle.iterdir()})

    def test_manifest_symlinks_do_not_fall_back_to_archive_only_checks(self):
        bundle = self.root / 'files'
        bundle.mkdir()
        shutil.copyfile(ROOT / 'install.sh', bundle / 'install.sh')
        shutil.copyfile(self.archive, bundle / ARCHIVE)
        target = self.root / 'outside.tsv'
        (bundle / 'manifest.tsv').symlink_to(target)
        for present in (False, True):
            if present:
                target.write_text('not a manifest')
            result = self.offline_installer(bundle)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn('regular file for manifest.tsv', result.stderr)
            self.assertNotIn('No manifest.tsv found', result.stdout)
            self.assertFalse(self.log.exists())

    def test_local_manifest_requires_matching_embedded_or_supplied_native_installer(self):
        bundle = self.root / 'files'
        bundle.mkdir()
        shutil.copyfile(ROOT / 'install.sh', bundle / 'install.sh')
        original = (ROOT / 'deploy/native/install.sh').read_bytes()
        native = bundle / 'native-install.sh'
        def manifest(blob):
            rows = ['format\toss-transfer-go-v1', 'version\t' + TAG[1:], 'commit\t' + COMMIT,
                    f'asset\tnative-install.sh\t{hashlib.sha256(blob).hexdigest()}\t{len(blob)}']
            (bundle / 'manifest.tsv').write_text('\n'.join(rows) + '\n')
        manifest(original + b'# stale')
        result = self.offline_installer(bundle)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('checksum mismatch', result.stderr)
        manifest(original)
        native.write_text('#!/bin/bash\necho WRONG_INSTALLER\n')
        result = self.offline_installer(bundle)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('checksum mismatch', result.stderr)
        self.assertNotIn('WRONG_INSTALLER', result.stdout)
        native.unlink()
        native.symlink_to(self.root / 'missing')
        result = self.offline_installer(bundle)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('Missing release file', result.stderr)
        self.assertFalse(self.log.exists())
        self.assertFalse((self.root / 'service').exists())

    def test_offline_bundle_in_current_directory_rejects_other_version(self):
        bundle = self.root / 'bundle'
        bundle.mkdir()
        shutil.copyfile(self.archive, bundle / ARCHIVE)
        tools = self.root / 'tools'
        tools.mkdir()
        shutil.copyfile(ROOT / 'install.sh', tools / 'install.sh')
        self.public_installer_shims()
        result = subprocess.run(['bash', str(tools / 'install.sh'), '--role', 'master', '--yes', '--lang', 'zh', '--version', '9.9.9'],
                                env=dict(self.env, TMPDIR=str(self.root.resolve())), text=True, capture_output=True, cwd=bundle)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('使用本地安装包目录（离线）: ' + str(bundle.resolve()), result.stdout)
        self.assertIn('本地安装包版本为 4.1.5，不是 9.9.9', result.stderr)
        self.assertFalse(self.log.exists(), 'offline installation made a network request')

    def disconnected(self, *args, role='master', locale='zh'):
        # Keep the real wrapper, its archive verifier and its staging logic.
        # Stop before installing services or executing fixture programs.
        self.public_installer_shims()
        folder = self.root / 'script only'
        folder.mkdir(exist_ok=True)
        entry = folder / 'install.sh'
        native = (ROOT / 'deploy/native/install.sh').read_text()
        probe = '''#!/bin/bash
while [[ $# -gt 0 ]]; do
    if [[ "$1" == --package-dir ]]; then
        cmp -s "$2/oss-transfer-linux-amd64.tar.gz" "$EXPECTED" || exit 85
        cmp -s "$0" "$2/native-install.sh" || exit 86
        echo VERIFIED_LOCAL
        exit 99
    fi
    shift
done
exit 87
'''
        entry.write_text((ROOT / 'install.sh').read_text().replace(native, probe))
        self.log.unlink(missing_ok=True)
        result = subprocess.run(
            ['bash', str(entry), '--role', role, '--yes', '--lang', locale,
             '--root-dir', str(self.root.resolve() / 'cluster'), *args],
            env=dict(self.env, TMPDIR=str(self.root.resolve()), DOWNLOAD_MAP='{}', EXPECTED=str(self.archive)),
            cwd=folder, text=True, capture_output=True, timeout=60,
        )
        self.assertNotIn('NEVER_EXECUTE', result.stdout + result.stderr)
        self.assertNotIn('WRONG_INSTALLER', result.stdout + result.stderr)
        self.assertNotIn('unbound variable', result.stderr)
        self.assertFalse(list(self.root.glob('oss-transfer-setup.*')))
        return result

    def seed_cache(self, role='master', legacy=False):
        home = self.root.resolve() / 'cluster' / role
        programs = home / 'bin'
        programs.mkdir(parents=True)
        data = home / 'data'
        cache = data / 'packages'
        cache.mkdir(parents=True)
        local = cache / ARCHIVE
        shutil.copyfile(self.archive, local)
        sha = hashlib.sha256(local.read_bytes()).hexdigest()
        record = f'role\t{role}\nversion\t{TAG[1:]}\ndataDir\t{data}\n'
        if not legacy:
            record += f'archiveSHA256\t{sha}\n'
        (programs / 'install.tsv').write_text(record)
        if role == 'master':
            (cache / 'manifest.tsv').write_text(
                f'format\toss-transfer-go-v1\nversion\t{TAG[1:]}\ncommit\t{COMMIT}\n'
                f'archive\tlinux\tamd64\t{ARCHIVE}\t{sha}\t{local.stat().st_size}\n')
            (cache / 'native-install.sh').write_text('#!/bin/bash\necho WRONG_INSTALLER\n')
            with tarfile.open(local) as package:
                (programs / 'oss-transfer-master').write_bytes(package.extractfile(PREFIX + 'oss-transfer-master').read())
        return local

    def test_disconnected_prints_versioned_links_and_absolute_destination(self):
        for version, path, tag, lang in [('latest', 'latest/download', 'latest', 'zh'),
                                         ('4.1.55-rc.1', 'download/v4.1.55-rc.1', 'v4.1.55-rc.1', 'en')]:
            with self.subTest(version=version):
                result = self.disconnected('--version', version, locale=lang)
                self.assertEqual(result.returncode, 1, result.stderr)
                self.assertTrue(self.log.exists())
                self.assertIn(f'https://github.com/MoonWX/oss-transfer/releases/{path}/{ARCHIVE}', result.stderr)
                self.assertIn(f'https://moonwx.s3.cn-north-1.jdcloud-oss.com/oss-transfer/{tag}/{ARCHIVE}', result.stderr)
                self.assertIn(str(self.root.resolve() / 'script only' / ARCHIVE), result.stderr)
                self.assertIn('--package ', result.stderr)
                self.assertNotIn('Cannot select a download source', result.stderr)
                self.assertIn('无法连接下载源' if lang == 'zh' else 'Download sources unavailable', result.stderr)
                self.assertFalse((self.root / 'cluster').exists())

    def test_automatic_and_forced_offline_reuse_existing_master(self):
        local = self.seed_cache()
        for options in [(), ('--offline',)]:
            result = self.disconnected('--upgrade', *options)
            self.assertEqual(result.returncode, 99, result.stderr)
            self.assertIn('VERIFIED_LOCAL', result.stdout)
            self.assertIn('缓存 ' + TAG, result.stdout)
            self.assertIn('无法检查更新', result.stdout)
            self.assertEqual(self.log.exists(), not options)
        self.assertEqual(local.read_bytes(), self.archive.read_bytes())

    def test_standalone_agent_cache_requires_its_recorded_digest(self):
        local = self.seed_cache('agent')
        result = self.disconnected('--offline', '--version', TAG, role='agent')
        self.assertEqual(result.returncode, 99, result.stderr)
        self.assertFalse(self.log.exists())
        local.write_bytes(local.read_bytes() + b'changed')
        result = self.disconnected('--offline', role='agent')
        self.assertEqual(result.returncode, 1)
        self.assertIn('缓存校验失败', result.stderr)
        self.assertFalse(self.log.exists())

    def test_legacy_master_cache_needs_matching_installed_binary(self):
        local = self.seed_cache(legacy=True)
        result = self.disconnected('--offline', '--version', TAG)
        self.assertEqual(result.returncode, 99, result.stderr)
        (local.parents[2] / 'bin' / 'oss-transfer-master').write_bytes(b'another build')
        result = self.disconnected('--offline')
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertIn('缓存校验失败', result.stderr)
        self.assertFalse(self.log.exists())

    def test_cache_does_not_override_pin_or_allow_implicit_downgrade(self):
        self.seed_cache()
        result = self.disconnected('--offline', '--version', '4.1.10')
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertIn('/v4.1.10/' + ARCHIVE, result.stderr)
        self.assertFalse(self.log.exists())
        agent = self.root / 'cluster/agent/bin'
        agent.mkdir(parents=True)
        (agent / 'install.tsv').write_text('role\tagent\nversion\t4.1.10\n')
        result = self.disconnected('--upgrade', '--offline', '--force', role='agent')
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertNotIn('VERIFIED_LOCAL', result.stdout)

    def test_cache_rejects_rewritten_manifest_archive_pair_and_unsafe_paths(self):
        local = self.seed_cache()
        manifest = local.parent / 'manifest.tsv'
        original = manifest.read_text()
        digest = hashlib.sha256(self.archive.read_bytes()).hexdigest()
        for attack in ('pair', 'link', 'permissions', 'duplicate', 'commit', 'size'):
            with self.subTest(attack=attack):
                manifest.write_text(original)
                local.unlink()
                shutil.copyfile(self.archive, local)
                if attack == 'pair':
                    local.write_bytes(local.read_bytes() + b'padding')
                    manifest.write_text(original.replace(digest, hashlib.sha256(local.read_bytes()).hexdigest())
                                        .replace(f'\t{self.archive.stat().st_size}\n', f'\t{local.stat().st_size}\n'))
                elif attack == 'link':
                    local.unlink()
                    local.symlink_to(self.archive)
                elif attack == 'permissions':
                    local.chmod(0o666)
                elif attack == 'duplicate':
                    manifest.write_text(original + original.splitlines()[-1] + '\n')
                elif attack == 'commit':
                    manifest.write_text(original.replace(COMMIT, 'b' * 40))
                elif attack == 'size':
                    manifest.write_text(original.replace(f'\t{local.stat().st_size}\n', '\t1\n'))
                result = self.disconnected('--offline')
                self.assertEqual(result.returncode, 1, result.stderr)
                self.assertIn('缓存校验失败', result.stderr)
                self.assertFalse(self.log.exists())

    def test_malformed_receipt_cannot_be_treated_as_a_legacy_installation(self):
        self.seed_cache()
        record = self.root / 'cluster/master/bin/install.tsv'
        for invalid in ('archiveSHA256\t\n', 'archiveSHA256\t' + 'a'*64 + '\narchiveSHA256\t\n'):
            record.write_text(record.read_text().split('archiveSHA256')[0] + invalid)
            result = self.disconnected('--offline')
            self.assertEqual(result.returncode, 1, result.stderr)
            self.assertIn('缓存校验失败', result.stderr)
            self.assertFalse(self.log.exists())

    def test_package_directory_checks_archive_before_loading_supplied_installer(self):
        local = self.seed_cache()
        script = local.parent / 'native-install.sh'
        manifest = local.parent / 'manifest.tsv'
        digest = hashlib.sha256(script.read_bytes()).hexdigest()
        with manifest.open('a') as stream:
            stream.write(f'asset\tnative-install.sh\t{digest}\t{script.stat().st_size}\n')
        local.write_bytes(b'x' * local.stat().st_size)
        result = self.disconnected('--package-dir', local.parent, '--upgrade')
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertIn('SHA-256', result.stderr)
        self.assertFalse(self.log.exists())

    def test_explicit_file_with_spaces_and_optional_digest_has_no_network_fallback(self):
        self.seed_cache()
        file = self.root / '重新命名 archived file.tar.gz'
        shutil.copyfile(self.archive, file)
        digest = hashlib.sha256(file.read_bytes()).hexdigest()
        result = self.disconnected('--package', file, '--sha256', digest.upper())
        self.assertEqual(result.returncode, 99, result.stderr)
        self.assertIn(str(file), result.stdout)
        self.assertFalse(self.log.exists())
        for options in [('--sha256', 'f'*64), ('--sha256', 'short'), ('--version', '4.1.77'),
                        ('--source', 'github'), ('--package-dir', self.root)]:
            with self.subTest(options=options):
                result = self.disconnected('--package', file, *options)
                self.assertEqual(result.returncode, 1, result.stderr)
                self.assertFalse(self.log.exists())
        file.unlink()
        file.symlink_to(self.archive)
        result = self.disconnected('--package', file)
        self.assertEqual(result.returncode, 1)
        self.assertIn(ARCHIVE, result.stderr)
        self.assertFalse(self.log.exists())

    def test_package_file_cannot_bypass_adjacent_manifest(self):
        local = self.seed_cache()
        manifest = local.parent / 'manifest.tsv'
        result = self.disconnected('--package', local)
        self.assertEqual(result.returncode, 99, result.stderr)
        manifest.write_text(manifest.read_text().replace(hashlib.sha256(local.read_bytes()).hexdigest(), 'f'*64))
        result = self.disconnected('--package', local)
        self.assertEqual(result.returncode, 1)
        self.assertIn('SHA-256', result.stderr)
        self.assertFalse(self.log.exists())
        local.unlink()
        result = self.disconnected('--package-dir', manifest.parent)
        self.assertIn('/' + TAG + '/' + ARCHIVE, result.stderr)
        self.assertFalse(self.log.exists())

    def test_public_compose_installer_accepts_internally_prepared_github_package(self):
        result = self.public_installer('compose')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('Install Docker Engine and the Compose plugin first', result.stderr)
        self.assertNotIn('Native configuration/package options', result.stderr)
        self.assertNotIn('PINNED_INSTALLER', result.stdout)
        self.assertFalse((self.root/'service').exists())


if __name__ == "__main__":
    unittest.main()
