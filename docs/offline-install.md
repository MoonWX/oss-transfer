# Offline installation

[中文](offline-install.zh-CN.md)

When the target hosts cannot reach the public internet, download the release files on a connected machine and copy them to the target hosts before installing. This page describes the full process: preparing the files, installing the Master, adding Agents (execution nodes), and upgrading or reinstalling afterwards. For the network requirements between hosts, see [Planning](planning.md). Agents need access to the Master and to the storage endpoints used by their tasks.

## 1. Prepare the files

On a connected machine, download the release files into one folder. Two sources carry identical content. One is JD Cloud OSS, with a fixed URL for the latest stable release: `https://moonwx.s3.cn-north-1.jdcloud-oss.com/oss-transfer/latest/<file>`. To download a specific version, replace `latest` with `v<version>`. The other is the assets attached to a [GitHub Release](https://github.com/MoonWX/oss-transfer/releases).

For Linux, macOS and FreeBSD, download `install.sh` and the archive for the host. Include `manifest.tsv` from the same release to verify the archive and serve packages to Agents on other platforms. This example uses Linux amd64.

```bash
(
set -euo pipefail
base=https://moonwx.s3.cn-north-1.jdcloud-oss.com/oss-transfer/latest
mkdir -p oss-transfer-offline
for file in install.sh manifest.tsv oss-transfer-linux-amd64.tar.gz; do
  curl -fL --retry 2 "$base/$file" -o "oss-transfer-offline/$file"
done
)
```

If you have machines on other platforms, download their archives as well. Each platform needs only one copy.

| Target | Archive |
| --- | --- |
| Linux amd64 | `oss-transfer-linux-amd64.tar.gz` |
| Linux arm64 | `oss-transfer-linux-arm64.tar.gz` |
| macOS | `oss-transfer-darwin-amd64.tar.gz` or `oss-transfer-darwin-arm64.tar.gz` |
| FreeBSD | `oss-transfer-freebsd-amd64.tar.gz` or `oss-transfer-freebsd-arm64.tar.gz` |
| Windows | `oss-transfer-windows-amd64.zip` or `oss-transfer-windows-arm64.zip` |

Apple Silicon corresponds to `arm64`. Linux also has `armv7`, `riscv64` and `loong64` packages with the same naming pattern.

The optional `manifest.tsv` records the size and SHA-256 of the entire archive. With just the archive, the script checks `VERSION`, the platform and `SHA256SUMS` inside the archive, then verifies the Master, Agent and CLI. Internal checks detect corruption but cannot establish the origin of the archive. If you obtained a SHA-256 value separately from a trusted source, use `--package FILE --sha256 HASH`. A mismatch stops installation.

To serve Agents on other platforms offline, include `manifest.tsv` and the corresponding archives from the same release. Select the whole folder with `--package-dir`.

To install directly on a Windows host, prepare `Install.ps1` and the corresponding Windows ZIP archive in a separate folder.

## 2. Copy and install the Master

Copy the folder to the offline host. Keep the original archive name and leave the file compressed. On Linux, open a terminal in that folder and run the following command.

```bash
bash install.sh
```

The script checks its own directory first, then the current directory. Use `--package-dir DIR` for a release folder or select one archive directly. Quote paths containing spaces.

```bash
sudo bash install.sh --role master --package "/mnt/usb/oss-transfer-linux-amd64.tar.gz"
```

If you brought only `install.sh` and the default download sources are unreachable, the script looks for verified packages from local Master and Agent installations, including those removed with `--keep-data`. Use `--offline` to skip download probes. If no usable cache exists, the script shows the file name, download links and destination. Enter an archive path at the prompt, or copy the file to the suggested location and press Enter.

The script shows which version it reused. It cannot check for a newer release while offline. If you specify `--version`, the archive must match it. To upgrade to another release, bring its archive. For custom installations, reuse the original `--root-dir` or `--install-dir` option.

Choose **Master + local Agent** and confirm. The local Agent joins automatically. The installer prints the console address and the initial password. Choose **Customize** for a standalone Master.

On Linux without systemd, the installer starts the services in the background. A first installation as a regular user goes under the home directory without sudo. After rebooting, run `bash install.sh start` as the installation user. Keep the script. You can move the archive elsewhere. Use `bash install.sh status` to check the services. See [background mode](install.md#linux-without-systemd).

Open `http://<master-ip>:1685`, sign in as `admin` with the initial password, and set a new password of at least 8 characters. For other items to verify, see [check the installation](install.md#check-the-installation).

The `sudo` examples below apply to system installations. On Linux, omit `sudo` and keep `--user` for user installations. Use `--user` for a macOS user service as well. On FreeBSD, run as root. On Windows, open Administrator PowerShell in the copied folder.

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\Install.ps1 -Role master
```

## 3. Add Agents

Open **Execution nodes → Add node** in the console, enter a node name and the Master address the node can reach, and choose **Generate join commands**. Copy the command for the target operating system and run it on the Agent host. On Linux, macOS and FreeBSD the command has the form `curl -fsSL '<link>' | bash`; run it as root or as a user with `sudo`. The dialog shows *Download source: this Master. The new node needs no internet access.*

The command downloads the installer and package from the Master, starts the Agent and joins the cluster. Once the node appears as online on the **Execution nodes** page, you can use it for transfers. Docker Agents require the image to be loaded on the host first; see the last note below.

When the Master is online, it fetches packages for other platforms as needed. To have the Agent download from the public internet instead, select **Public (automatic)** under **Download source** in the Add node dialog.

To [switch an existing Agent to another Master](install.md#switch-an-agent-to-another-master), stop the old tasks and use the new Master’s join command. If the host cannot download the script, place the matching installer, checksum manifest and platform package together. Run `bash install.sh`, choose the option to rejoin or switch clusters and paste the invitation link. In background mode, select **More** first. On Windows, select the corresponding option in `Install.ps1`. The package can be offline, but the Agent must reach the destination Master to check registration and join. A confirmed switch preserves the old data. The new cluster cannot resume old tasks.

## Upgrade and reinstall

Offline hosts cannot use **Software updates** in the console, because it downloads from GitHub or JD Cloud OSS. The upgrade procedure is similar to the initial installation: prepare a folder with the new version following step 1 and copy it to each host that needs upgrading.

Stop running tasks before you begin. Upgrade the Master first, then each Agent one at a time. In the new folder, run:

```bash
sudo bash install.sh --role master --upgrade --yes
# On each Agent host:
sudo bash install.sh --role agent --upgrade --yes
```

Use `--package-dir` if the files are in a different directory from the installer. On Windows, add `-Upgrade` to the original command. For Agents, specify `-Role agent`.

Upgrades preserve the existing configuration, tasks and node identities. After upgrading, confirm that all nodes are online and running the same version before resuming tasks. Several v4.1.42 features require the Agents to be at v4.1.42 as well; see [upgrading to v4.1.42](operations.md#upgrading-to-v4142). Running the same version again on a healthy installation changes nothing unless you add `--force`.

To reinstall after removing the software, keep the original configuration and the entire data directory, including the `.db.key` file. Rerun the installer with the original paths if you used custom directories; see [reinstall without losing data](install.md#reinstall-without-losing-data). Uninstalling works offline: `sudo bash install.sh --uninstall --role agent` does not download anything (see [uninstall](install.md#uninstall)).

## Notes

- Offline native installation on Linux needs Bash 4.2 or later, tar, gzip, a SHA-256 tool and standard Unix utilities. Background mode needs readable `/proc`. Local installation works without systemd or curl. On FreeBSD, run `pkg install -y bash curl` before disconnecting.
- All packages must come from the same release. When an offline Master is missing a package for an Agent platform, add that archive to the original installation folder and run the Master upgrade command above to import it. This restarts the Master.
- Invitations expire and can only be used once. Generate a new one when needed.
- A successful upgrade deletes its temporary backup automatically. A failed upgrade attempts to restore the previous version and retains the backup. If you plan to downgrade, make a separate backup beforehand; see [backup and restore](operations.md#backup-and-restore).
- For Docker Compose, install Docker and Compose beforehand. Place the matching `manifest.tsv` or platform archive beside the script. Import the matching image with `docker load -i FILE`. Run `sudo bash install.sh --method compose --offline`. This skips dependency downloads and image pulls. A missing image or mismatched commit stops installation. See [Docker Compose](docker-compose.md).
