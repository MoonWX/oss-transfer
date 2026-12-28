#!/usr/bin/env python3
"""Check the Linux Compose Agent join: failures clean up and the command can be rerun."""
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import unittest


ROOT = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location("download_source_tests", Path(__file__).with_name("test-download-source.py"))
DOWNLOAD = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(DOWNLOAD)

# A Docker CLI stand-in. Compose state lives in files so reruns see earlier runs.
DOCKER = r'''#!/bin/bash
printf '%s\n' "$*" >> "$DOCKER_LOG"
state=$DOCKER_STATE
case "$1" in
  info|pull) exit 0;;
  image) printf '%s\n' "$EXPECTED_COMMIT"; exit 0;;
  inspect)
    case "$3" in
      *Mounts*) echo "bind:${MOUNT_DIR:-$AGENT_DATA}";;
      *Networks*) echo qa_default;;
      '{{.Image}}') printf 'sha256:%064d\n' 1;;
      *) if [[ -e "$state/stopped" ]]; then echo exited; else echo running; fi;;
    esac
    exit 0;;
  ps)
    if [[ -f "$state/project" ]]; then
      if [[ "$*" == *--no-trunc* ]]; then printf '%064d\n' 2; else echo existing-container; fi
    fi
    exit 0;;
  stop) touch "$state/stopped"; exit 0;;
  start)
    if [[ "$UP" == fail && -e "$state/switched" ]]; then exit 8; fi
    if [[ "$UP" == disconnected && -e "$state/switched" ]]; then exit 0; fi
    rm -f "$state/stopped" "$AGENT_DATA/.oss-transfer-awaiting-master"; exit 0;;
  run)
    [[ "$OSS_TRANSFER_JOIN_TOKEN" == join-token ]] || exit 9
    case "$*" in
      *--plan-enrollment*) printf '%s\t%s\n' "${PLAN:-switch}" "${ORIGIN:-http://10.0.0.2:1685}";;
      *--rollback-master-switch*) rm -f "$state/switched" "$AGENT_DATA/.oss-transfer-awaiting-master";;
      *--switch-master*) touch "$state/switched"; echo pending > "$AGENT_DATA/.oss-transfer-awaiting-master"; echo /data/.oss-transfer-switch-example/previous;;
      *) exit 8;;
    esac
    exit 0;;
  compose)
    [[ "$2" == version ]] && exit 0
    case "$*" in
      *' config --quiet'*) exit 0;;
      *' run --rm '*)
        touch "$state/network"
        case "$ENROLL" in
          ok) [[ "$OSS_TRANSFER_JOIN_TOKEN" == join-token ]] || exit 9; echo enrolled >> "$AGENT_DATA/agent.db"; echo 'Agent enrolled: agent-1'; exit 0;;
          unavailable) echo pending >> "$AGENT_DATA/agent.db"; echo 'enroll Agent: HTTP 503' >&2; exit 1;;
          rejected) echo pending >> "$AGENT_DATA/agent.db"; echo 'enroll Agent: HTTP 403' >&2; exit 1;;
          denied) echo 'open /data/agent.db: permission denied' >&2; exit 1;;
          refused) echo 'enroll Agent: dial tcp 127.0.0.1:1685: connect: connection refused' >&2; exit 1;;
          conflict) echo pending >> "$AGENT_DATA/agent.db"; echo 'enroll Agent: HTTP 409: Agent identity or address is already registered' >&2; exit 1;;
        esac;;
      *' up -d'*) [[ "$UP" == fail ]] && { echo 'port is already allocated' >&2; exit 1; }; touch "$state/project"; exit 0;;
      *' ps -q '*) echo agent-container; exit 0;;
      *' down '*) rm -f "$state/network" "$state/project"; exit 0;;
    esac;;
esac
exit 0
'''


class ComposeJoin(unittest.TestCase):
    def setUp(self):
        self.base = DOWNLOAD.DownloadSourceTests("test_fixed_version_uses_tag_endpoint")
        self.base.setUp()
        self.addCleanup(self.base.doCleanups)
        self.root = self.base.root.resolve()
        self.base.metadata.write_text(json.dumps(self.base.release))
        self.state = self.root / "docker-state"
        self.state.mkdir()
        self.bin = self.root / "bin"
        for name, body in {
            "uname": '#!/bin/sh\ncase "$1" in -s) echo "${FAKE_OS:-Linux}";; -m) echo x86_64;; esac\n',
            "id": '#!/bin/sh\necho "${FAKE_UID:-0}"\n',
            "chown": "#!/bin/sh\nexit 0\n",
            "sudo": '#!/bin/sh\necho sudo >> "$DOCKER_LOG"\nexit 97\n',
            "docker": DOCKER,
        }.items():
            (self.bin / name).write_text(body)
            (self.bin / name).chmod(0o755)
        self.log = self.root / "docker.log"
        self.service = self.root / "service"
        self.data = self.root / "data"

    def join(self, enroll="ok", up="ok", args=(), invitation=True, offline=False, **env):
        source = ["--source", "github"]
        if offline:
            source = ["--offline", "--package-dir", str(self.root)]
            (self.root / "manifest.tsv").write_text(
                f"format\toss-transfer-go-v1\nversion\t{DOWNLOAD.TAG[1:]}\ncommit\t{DOWNLOAD.COMMIT}\n")
        environment = dict(self.base.env, TMPDIR=str(self.root), DOCKER_LOG=str(self.log), DOCKER_STATE=str(self.state),
                           EXPECTED_COMMIT=DOWNLOAD.COMMIT, ENROLL=enroll, UP=up, AGENT_DATA=str(self.data), **env)
        enrollment = ["--master-url", "http://10.0.0.1:1685", "--token-stdin"] if invitation else []
        environment.pop("TRANSFER_JOIN_TOKEN", None)
        environment.pop("OSS_TRANSFER_JOIN_TOKEN", None)
        return subprocess.run(
            ["bash", str(ROOT / "install.sh"), "--role", "agent", "--method", "compose", *source,
             "--version", DOWNLOAD.TAG, "--yes", "--no-deps", *enrollment,
             "--install-dir", str(self.service), "--data-dir", str(self.data), *args],
            input="join-token\n" if invitation else "", env=environment, text=True, capture_output=True,
            start_new_session=True,  # Never read confirmation from the developer's terminal.
        )

    def calls(self):
        return self.log.read_text() if self.log.exists() else ""

    def master(self, *args, first_status='200'):
        (self.root / 'manifest.tsv').write_text(
            f'format\toss-transfer-go-v1\nversion\t{DOWNLOAD.TAG[1:]}\ncommit\t{DOWNLOAD.COMMIT}\n')
        (self.bin / 'curl').write_text('''#!/bin/sh
printf 'curl %s\\n' "$*" >> "$DOCKER_LOG"
if test -f "$DOCKER_STATE/probed"; then printf '200'
else touch "$DOCKER_STATE/probed"; printf '%s' "$PROBE_STATUS"; fi
''')
        (self.bin / 'hostname').write_text('#!/bin/sh\necho 10.1.2.3\n')
        (self.bin / 'hostname').chmod(0o755)
        env = dict(self.base.env, TMPDIR=str(self.root), DOCKER_LOG=str(self.log),
                   DOCKER_STATE=str(self.state), EXPECTED_COMMIT=DOWNLOAD.COMMIT, UP='ok',
                   PROBE_STATUS=first_status)
        return subprocess.run(
            ['bash', str(ROOT / 'install.sh'), '--yes', '--lang', 'en', '--role', 'master',
             '--method', 'compose', '--offline', '--package-dir', str(self.root),
             '--install-dir', str(self.service), '--data-dir', str(self.data), *args],
            env=env, text=True, capture_output=True, timeout=30)

    def check_publication(self, options, mapping, probe, url, wildcard=False):
        result = self.master(*options)
        self.assertEqual(result.returncode, 0, result.stderr)
        compose = self.service / 'docker-compose.yml'
        original = compose.read_text()
        self.assertIn("    ports: ['" + mapping + ":1685']", original)
        self.assertIn("    command: ['oss-transfer-master', '--data-dir', '/data']", original)
        self.assertNotIn('--listen', original)
        self.assertIn('http://' + probe + '/healthz', self.calls())
        self.assertIn('--globoff', self.calls())
        self.assertIn('--noproxy *', self.calls())
        self.assertIn('Web UI: http://' + url + '\n', result.stdout)
        self.assertEqual('all interfaces' in result.stdout, wildcard)
        for retry in (options, ['--upgrade']):
            again = self.master(*retry)
            self.assertEqual(again.returncode, 0, again.stderr)
            self.assertEqual(compose.read_text(), original)
        self.assertEqual(self.calls().count(' up -d'), 1)

    def test_local_ipv4_publication_keeps_container_internal_port(self):
        self.check_publication(['--listen', '127.0.0.1:18085'], '127.0.0.1:18085',
                               '127.0.0.1:18085', '127.0.0.1:18085')

    def test_local_ipv6_publication_probes_bracketed_address(self):
        self.check_publication(['--listen', '[::1]:18085'], '[::1]:18085',
                               '[::1]:18085', '[::1]:18085')

    def test_health_redirect_does_not_signal_readiness(self):
        result = self.master('--listen', '127.0.0.1:18085', first_status='302')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.calls().count('http://127.0.0.1:18085/healthz'), 2)

    def test_original_compose_port_and_warning_when_exposed(self):
        self.check_publication(['--port', '18085'], '18085', '127.0.0.1:18085', '10.1.2.3:18085', True)
        config = self.service / 'docker-compose.yml'
        original = config.read_bytes()
        mismatch = self.master('--listen', '127.0.0.1:18085')
        self.assertNotEqual(mismatch.returncode, 0)
        self.assertIn('ports', mismatch.stderr)
        self.assertEqual(original, config.read_bytes())

    def test_invalid_bindings_do_not_start_compose(self):
        for binding in ('127.0.0.1:0', '[::1]:65536', '127.0.0.1:123:456', '::1:123',
                        '127.0.0.1', '[::1]:1685/tcp', '127.0.0.1:443\n', '127.0.0.1:80-81'):
            with self.subTest(binding=binding):
                result = self.master('--listen', binding)
                self.assertNotEqual(result.returncode, 0)
                self.assertFalse(self.service.exists())
                self.assertFalse(self.data.exists())
                self.assertEqual(self.calls(), '')

    def test_offline_image_must_match_before_creating_files(self):
        docker = self.bin / "docker"
        docker.write_text(DOCKER.replace('"$EXPECTED_COMMIT"', '"wrong"'))
        result = self.join(offline=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('docker load', result.stderr)
        self.assertNotIn('pull ', self.calls())
        self.assertFalse(self.service.exists())
        self.assertFalse(self.data.exists())

    def test_offline_image_is_never_pulled_even_for_latest(self):
        result = self.join(offline=True, args=('--image', 'example/local:latest'))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("    pull_policy: never", (self.service / "docker-compose.yml").read_text())
        self.assertNotIn('pull ', self.calls())
        self.assertNotIn('Download source', result.stdout)

    def test_offline_compose_upgrade_keeps_project_without_suggesting_a_pull(self):
        self.service.mkdir()
        config = self.service / "docker-compose.yml"
        original = "# oss-transfer-project: edge-agent\nservices:\n  agent:\n    image: 'registry/app:older'\n"
        config.write_text(original)
        result = self.join(offline=True, args=('--upgrade',))
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("registry/app:4.1.5", result.stderr)
        self.assertIn("docker compose -p edge-agent", result.stderr)
        self.assertIn("up -d --pull never", result.stderr)
        self.assertNotIn(" pull", result.stderr)
        self.assertEqual(config.read_text(), original)
        self.assertNotIn("pull ", self.calls())
        self.assertNotIn("up -d", self.calls())

    def test_offline_existing_tag_still_requires_the_expected_image(self):
        result = self.join(offline=True, args=('--image', 'registry/test:latest'))
        self.assertEqual(result.returncode, 0, result.stderr)
        original = (self.service / "docker-compose.yml").read_text()
        for upgrade in ((), ('--upgrade',)):
            with self.subTest(upgrade=upgrade):
                args = (*upgrade, '--image', 'registry/test:latest')
                result = self.join(offline=True, args=args)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertIn("up -d --pull never", result.stdout)
                docker = self.bin / 'docker'
                docker.write_text(DOCKER.replace('"$EXPECTED_COMMIT"', '"wrong"'))
                result = self.join(offline=True, args=args)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("docker load", result.stderr)
                self.assertNotIn(" pull", result.stderr)
                self.assertEqual((self.service / "docker-compose.yml").read_text(), original)
                docker.write_text(DOCKER)

    def installed_agent(self):
        result = self.join(offline=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        (self.data / "cli-cluster.json").write_text('{"role":"agent","masterUrl":"http://10.0.0.2:1685"}')
        self.log.write_text("")
        return (self.service / "docker-compose.yml").read_bytes()

    def test_switch_uses_only_verified_existing_container_and_requires_consent(self):
        config = self.installed_agent()
        result = self.join(offline=True, PLAN="current", ORIGIN="http://10.0.0.1:1685")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("already joined", result.stdout)
        result = self.join(offline=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("--switch-master", result.stderr)
        self.assertNotIn("stop ", self.calls())
        self.assertNotIn("join-token", self.calls() + result.stderr)
        result = self.join(offline=True, args=("--switch-master",))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn(str(self.data / ".oss-transfer-switch-example/previous"), result.stdout)
        self.assertEqual((self.service / "docker-compose.yml").read_bytes(), config)
        self.assertTrue((self.state / "switched").exists())
        self.assertFalse((self.state / "stopped").exists())
        self.assertIn("stop --time 45", self.calls())
        self.assertIn("--network qa_default", self.calls())
        self.assertIn("--pull never", self.calls())
        self.assertNotIn("down ", self.calls())
        self.assertNotIn("join-token", self.calls())

    def test_switch_refuses_foreign_mount_and_wrong_offline_image(self):
        self.installed_agent()
        result = self.join(offline=True, args=("--switch-master",), MOUNT_DIR="/other/data")
        self.assertNotEqual(result.returncode, 0)
        docker = self.bin / "docker"
        docker.write_text(DOCKER.replace('"$EXPECTED_COMMIT"', '"wrong"'))
        result = self.join(offline=True, args=("--switch-master",))
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("docker load", result.stderr)
        self.assertNotIn("stop ", self.calls())
        self.assertNotIn("--plan-enrollment", self.calls())

    def test_switch_reverts_if_master_never_acknowledges_connection(self):
        self.installed_agent()
        result = self.join(offline=True, args=("--switch-master",), up="disconnected")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("No connection to the new Master", result.stderr)
        self.assertIn("--rollback-master-switch", self.calls())
        self.assertFalse((self.state / "switched").exists())
        self.assertFalse((self.state / "stopped").exists())

    def test_switch_restores_running_container_on_failure(self):
        config = self.installed_agent()
        result = self.join(offline=True, args=("--switch-master",), up="fail")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("--rollback-master-switch", self.calls())
        self.assertEqual((self.service / "docker-compose.yml").read_bytes(), config)
        self.assertFalse((self.state / "switched").exists())
        self.assertFalse((self.state / "stopped").exists())
        self.assertIn("start ", self.calls().split("--rollback-master-switch")[-1])

    def test_failed_enrollment_cleans_up_and_the_same_command_succeeds_again(self):
        result = self.join(enroll="denied")
        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertIn("permission denied", result.stderr)
        self.assertIn("UID 65532", result.stderr)
        self.assertIn("Removed the containers, network and files created by this attempt", result.stderr)
        self.assertIn(" down --remove-orphans", self.calls())
        self.assertFalse(self.service.exists())
        self.assertFalse(self.data.exists())
        self.assertFalse((self.state / "network").exists())

        result = self.join(enroll="ok")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("Agent enrolled: agent-1", result.stdout)
        self.assertNotIn("Existing files", result.stderr)
        # Uninstall reads the project and data directory back from this file.
        compose = (self.service / "docker-compose.yml").read_text()
        self.assertIn("# oss-transfer-project: oss-transfer-agent\n", compose)
        self.assertIn(f"      - '{self.data}:/data'\n", compose)

    def test_unreachable_master_explains_container_localhost(self):
        result = self.join(enroll="refused")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("cannot reach the Master at http://10.0.0.1:1685", result.stderr)
        self.assertFalse(self.service.exists())

    def test_messages_follow_the_console_language(self):
        result = self.join(enroll="denied", OSS_TRANSFER_INSTALL_LANG="zh")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("下载源", result.stdout)
        self.assertIn("已清理本次创建的容器、网络和文件", result.stderr)
        self.assertIn("Agent 加入失败", result.stderr)

    def test_enrolled_agent_keeps_its_identity_when_the_container_cannot_start(self):
        self.data.mkdir()
        result = self.join(up="fail")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("The Agent is enrolled, but its container did not start", result.stderr)
        self.assertNotIn("Removed the containers", result.stderr)
        self.assertTrue((self.service / "docker-compose.yml").is_file())
        self.assertTrue(self.data.is_dir())
        self.assertNotIn(" down ", self.calls())

    def test_leftovers_from_an_unfinished_attempt_are_explained(self):
        self.service.mkdir()
        (self.service / "docker-compose.yml").write_text("services: {}\n")
        result = self.join()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("is not empty", result.stderr)
        self.assertIn("--uninstall --method compose --role agent", result.stderr)
        self.assertIn("--dry-run", result.stderr)
        self.assertNotIn("rm -rf", result.stderr)
        self.assertNotIn("upgrad", result.stderr)
        self.assertTrue((self.service / "docker-compose.yml").is_file(), "existing files must not be removed")

        (self.state / "project").write_text("")
        result = self.join()
        self.assertIn("An installation already exists", result.stderr)
        compose = f"docker compose -p oss-transfer-agent -f {self.service}/docker-compose.yml"
        # The file pins its image tag, so pulling alone would not upgrade.
        self.assertIn(f"change the image in {self.service}/docker-compose.yml to moonwx/osstransfer:4.1.5, then run: "
                      f"{compose} pull && {compose} up -d", result.stderr)

    def test_unconfirmed_join_keeps_the_identity_and_the_same_command_finishes_it(self):
        result = self.join(enroll="unavailable")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("HTTP 503", result.stderr)
        self.assertIn(f"Its identity is kept in {self.data}", result.stderr)
        self.assertNotIn("Removed the containers", result.stderr)
        self.assertNotIn("rm -rf", result.stderr)
        self.assertTrue((self.data / "agent.db").is_file())
        self.assertTrue((self.service / "docker-compose.yml").is_file())

        result = self.join(enroll="ok")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("Existing agent data found", result.stdout)
        self.assertEqual((self.data / "agent.db").read_text(), "pending\nenrolled\n")

    def test_rejected_join_rolls_back(self):
        result = self.join(enroll="rejected")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("invitation is invalid", result.stderr)
        self.assertIn("Removed the containers, network and files created by this attempt", result.stderr)
        self.assertFalse(self.data.exists())
        self.assertFalse(self.service.exists())

    def test_retained_agent_starts_without_enrolling_but_new_agent_still_needs_an_invitation(self):
        result = self.join(invitation=False)
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(self.service.exists())
        self.data.mkdir()
        (self.data / "agent.db").write_bytes(b"existing identity")
        (self.data / "agent.db.key").write_bytes(b"existing key")
        result = self.join(invitation=False)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn("--enroll-only", self.calls())
        self.assertIn(" up -d", self.calls())
        self.assertEqual((self.data / "agent.db").read_bytes(), b"existing identity")
        self.assertEqual((self.data / "agent.db.key").read_bytes(), b"existing key")

    def test_kept_data_is_reused_and_never_offered_for_deletion(self):
        # What --uninstall --keep-data or docker compose down leaves behind.
        self.data.mkdir()
        (self.data / "agent.db").write_text("kept\n")
        result = self.join(enroll="ok")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn(f"Existing agent data found in {self.data}", result.stdout)
        self.assertEqual((self.data / "agent.db").read_text(), "kept\nenrolled\n")

        # Failing later must not remove reused data either.
        (self.state / "project").unlink()
        (self.service / "docker-compose.yml").unlink()
        result = self.join(enroll="rejected")
        self.assertNotEqual(result.returncode, 0)
        self.assertTrue((self.data / "agent.db").is_file())

        # Other files beside reused data are never answered with rm -rf.
        (self.service / "notes.txt").write_text("operator notes")
        result = self.join(enroll="ok")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("contains other files", result.stderr)
        self.assertNotIn("rm -rf", result.stderr)
        self.assertTrue((self.data / "agent.db").is_file())

    def test_data_in_use_or_of_the_other_role_is_not_touched(self):
        self.data.mkdir()
        (self.data / "master.db").write_text("master")
        result = self.join(enroll="ok")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("holds master data, not agent data", result.stderr)
        self.assertNotIn("rm -rf", result.stderr)
        (self.data / "master.db").unlink()
        (self.data / "agent.db").write_text("kept")
        (self.state / "project").write_text("")
        result = self.join(enroll="ok")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("is in use by container(s): existing-container", result.stderr)
        self.assertNotIn("rm -rf", result.stderr)
        self.assertEqual((self.data / "agent.db").read_text(), "kept")

    def test_force_is_ignored_for_compose(self):
        result = self.join(args=("--force",))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn("Native configuration/package options", result.stderr)
        self.assertIn("--force applies to native installations only", result.stdout)

    def test_upgrade_names_the_installation_project_and_file(self):
        # The project recorded in the Compose file, not the directory name,
        # must be used: a bare docker compose up -d would start a second
        # container on the same data.
        self.service.mkdir()
        (self.service / "docker-compose.yml").write_text("# oss-transfer-project: edge-agent\nservices: {}\n")
        result = self.join(args=("--upgrade",))
        self.assertNotEqual(result.returncode, 0)
        compose = f"docker compose -p edge-agent -f {self.service}/docker-compose.yml"
        self.assertIn(f"{compose} pull", result.stderr)
        self.assertIn(f"{compose} up -d", result.stderr)

    def test_upgrade_says_to_change_the_pinned_image_first(self):
        # The installer writes a pinned tag: pull and up -d alone would keep
        # running the same version without any error.
        self.service.mkdir()
        (self.service / "docker-compose.yml").write_text(
            "# oss-transfer-project: oss-transfer-agent\nservices:\n  agent:\n    image: 'registry.example/osstransfer:4.1.4'\n")
        result = self.join(args=("--upgrade",))
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("does not upgrade Compose installations", result.stderr)
        self.assertIn(f"change the image in {self.service}/docker-compose.yml to registry.example/osstransfer:4.1.5", result.stderr)
        (self.service / "docker-compose.yml").write_text(
            "# oss-transfer-project: oss-transfer-agent\nservices:\n  agent:\n    image: 'registry.example/osstransfer:4.1.5'\n")
        result = self.join(args=("--upgrade",))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("already uses registry.example/osstransfer:4.1.5; nothing was changed", result.stdout)
        result = self.join(args=("--upgrade",), OSS_TRANSFER_INSTALL_LANG="zh")
        self.assertIn("已使用 registry.example/osstransfer:4.1.5，未做任何更改", result.stdout)

    def test_registered_node_is_not_told_to_check_its_connection(self):
        result = self.join(enroll="conflict")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("HTTP 409", result.stderr)
        self.assertIn("already registered on the Master", result.stderr)
        self.assertIn("remove the old node in Nodes first", result.stderr)
        self.assertNotIn("cannot reach the Master", result.stderr)

    def test_docker_desktop_is_pointed_to_the_docker_command_before_sudo(self):
        result = self.join(FAKE_OS="Darwin", FAKE_UID="501")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Docker Compose installation needs Linux", result.stderr)
        self.assertIn("Nodes > Add node > Docker", result.stderr)
        self.assertNotIn("sudo", self.calls())


if __name__ == "__main__":
    unittest.main()
