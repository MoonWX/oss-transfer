# Install, upgrade and uninstall

[中文](install.zh-CN.md)

This page covers the entire process of installing OSS Transfer on a server, from the first installation command to confirming that the service is running. Upgrading, uninstalling and installing the CLI on a workstation are also here. For the shortest path on Linux, see the [quick start](../README.md#quick-start). When the host cannot reach the public internet, see [offline installation](offline-install.md); for container deployments, see [Docker Compose](docker-compose.md).

If you need to set up a cluster for a large-scale migration, read [planning](planning.md) (topology, ports, storage permissions, sizing) and [security](security.md) (TLS, credentials, passwords) before you install.

## Before you start

Linux requires Bash 4.2 or later, tar, gzip and a SHA-256 tool. Online downloads require curl 7.29 or later. The installer uses systemd when available and starts background processes on hosts without it. For macOS, Windows and FreeBSD, see [other systems](#other-systems).

The Master listens on TCP `1685` by default. Browsers, the CLI and every Agent (execution node) must be able to reach this port. Agents do not need any inbound port open. See [planning](planning.md) for the full port list.

Linux systemd services, FreeBSD rc.d services and macOS system services run as root. On Linux and macOS, `--user` installs for the current account. Windows services run as LocalSystem. Agents started with the Docker command from the console run as UID 65532 in the container.

## Install on Linux

Run the command below on the Master host. Select the role on first use. Run the same command again to upgrade, add the queue component or uninstall.

```sh
curl -fsSL https://github.com/MoonWX/oss-transfer/releases/latest/download/install.sh | sudo bash
```

From mainland China, replace the URL with the mirror `https://moonwx.s3.cn-north-1.jdcloud-oss.com/oss-transfer/latest/install.sh`.

On first use, select **Master + local Agent**, review the plan and confirm. The local Agent joins automatically. On another host, choose **Join a Master** and paste the invitation link. Choose **Customize** to install only the Master, select a port or use Docker Compose.

To pass options through a pipe, place them after `bash -s --`. For example, to install a Master and a local Agent unattended:

```sh
curl -fsSL https://github.com/MoonWX/oss-transfer/releases/latest/download/install.sh | sudo bash -s -- --role master --with-agent --yes
```

Save the script as `install.sh` and run `bash install.sh --help` to see the options. For manual use, place it beside the extracted programs and run `bash install.sh run --help`.

### Check the installation

After a successful installation, the installer prints the following output (paths and addresses vary on your host; labels are in Chinese when the installation language is Chinese):

```text
Service: oss-transfer-master
Configuration: /opt/oss-transfer/master/config/service.json
Log: /opt/oss-transfer/master/data/logs/service.log
Installation: /opt/oss-transfer/master/bin
CLI: /usr/local/bin/oss-transfer-cli
Tasks: /usr/local/bin/oss-transfer-cli task list
Queue component: /opt/oss-transfer/master/bin/oss-transfer-queue

=== master <version> · Installed successfully ===
Web UI: http://10.0.0.5:1685

Initial administrator: admin
Initial password: <printed once>
```

Confirm three things:

1. Run `sudo systemctl status oss-transfer-master` and verify that the status is `active (running)`. The Agent service name is `oss-transfer-agent`.
2. Open the **Web UI** address in a browser and sign in with `admin` and the initial password. You must change the password on first login: at least 8 characters, not a common or easily guessed password, and different from the user name and the initial password.
3. If a local Agent was installed, run `sudo oss-transfer-cli node list` on the Master host. You should see it listed as online.

> The initial password is printed only once. If you lose it, follow [reset the administrator password](operations.md#reset-the-administrator-password).

When the installer reports an error, consult this table:

| Message | What to do |
| --- | --- |
| `Cannot listen on …: port 1685 is already in use by …` | Stop the program that occupies the port, or use `--port` to choose a different port (Master only; see [paths and ports](#paths-and-ports)). The installer made no changes. |
| `Startup timed out after …s` | Check the log and `systemctl status` named in the message, fix the issue, then run the same command again. |
| `Startup failed: this Agent was removed from the cluster on the Master` | This Agent's enrollment was revoked. Go to **Execution nodes > Add node** and copy a new join command, or [uninstall](#uninstall) the Agent. |
| `… is already v… and running; nothing was changed. Add --force to reinstall it.` | The same version is already installed and running normally. Add `--force` only if you truly need to reinstall. |
| `… data was last used by …; … is older and may not read it` | The version to be installed is older than the one that last used the data. Install the version shown in the message with `--version`; add `--force` only if you truly need the older version. The installer made no changes. |

### Add Agents

Open **Execution nodes > Add node** in the console, enter a node name and a Master address that the new node can reach, and choose **Generate join commands**. Copy the command for the target system and run it on that host. The native command for Linux, macOS and FreeBSD looks like `curl -fsSL '<link>' | bash`: run it as root, or as a user who can `sudo` (the installer restarts itself through `sudo` and asks for the password). Within a few seconds the node appears as online on the **Execution nodes** page.

From the CLI, `oss-transfer-cli agent invite` prints the same commands; see [CLI](cli.md#add-and-remove-agents). For the Docker method, see [Docker Compose](docker-compose.md).

<p align="center"><img src="images/join-command.en.png" width="720" alt="Add node dialog with the join command and the copy button highlighted"></p>

### Switch an Agent to another Master

Keep the existing installation, directories and service name. For a software upgrade only, use `--upgrade` without an invitation.

1. Check that the old tasks on this node have finished or stopped. A new cluster cannot resume them.
2. On the destination Master, open **Execution nodes → Add node** and generate a join command. Run it on the original host using the same installation method, account and any custom paths.
3. The installer checks the registration first. If asked to switch clusters, verify the addresses and enter `y`. Press Enter to cancel. Check that the node is online under **Execution nodes** on the destination Master.

| Registration | Installer action |
| --- | --- |
| The original Master still recognizes the node | Keep the identity and data. If the address changed, verify the original registration before updating the connection. |
| The original Master previously removed this node | Rejoin with a fresh invitation and keep the local data. |
| The destination Master has no record of the node | Require confirmation even at the same address. Preserve the old data and join with a new identity. If you expected the original cluster, cancel and check the Master database. |

The installer renames the database, key and related state within the data directory into `.oss-transfer-switch-<id>/previous` and prints the path. The old data still occupies disk space. The switch avoids a second copy of the database. The new Agent uses the same service name and paths. A Master on the same host and files already transferred stay in place. If the native service fails to start, the installer attempts to restore the previous service and data. Generate a fresh command if the invitation was used.

Neither `--yes` nor `-Yes` authorizes a cluster change. For unattended operation, first check that the old tasks can stop, then explicitly supply `--switch-master` or `-SwitchMaster` on Windows with a new invitation. If the installer reports that the version is too old, update the destination Master and package first. For manual deployments, use the [run script](../README.md). For containers, see [Docker Compose](docker-compose.md#the-linux-compose-installer).

## Other systems

### Linux without systemd

Keep `install.sh`. Leave the platform archive compressed. The installer starts background processes and retries after a crash. An intentional stop or removal of an Agent from the cluster prevents automatic restart. If an existing systemd installation loses its connection to the service manager, restore systemd first. The installer keeps the existing installation.

After a host reboot, run `bash install.sh start` as the installation user. This works without network access or the package. Running `bash install.sh` again shows the status and offers start, stop and restart actions. Choose **More** to upgrade, add the queue component or uninstall.

```bash
bash install.sh status
bash install.sh restart --role agent
bash install.sh stop
bash install.sh start
```

Without `--role`, the Agent stops before the Master and starts after it. Repeat the original `--root-dir` or `--install-dir` for custom locations. Manage a root installation as root. For a user installation, keep the same account and `--user`. The default user directory is `$HOME/.local/share/oss-transfer` and the CLI is at `$HOME/.local/bin/oss-transfer-cli`.

Background mode needs readable `/proc`. Start the services again after a host reboot, a container exit or session cleanup that terminates processes. In a container, use a persistent volume for data and keep the main process running. Upgrade background installations with `bash install.sh --upgrade`.

### Older systemd

The installer and online updates support systemd 219, Bash 4.2 and curl 7.29 or later; the installation command is the same as on other Linux systems. Older systemd versions differ in two ways during online updates:

- Before systemd 236, a failed online update leaves its helper unit `oss-transfer-update-*` in a failed state. Run `systemctl reset-failed` to clear it.
- Before systemd 240, if the update helper process cannot start, the failure is not reported immediately; it appears only after the timeout.

### macOS

Install a service for the current user:

```sh
curl -fsSL https://github.com/MoonWX/oss-transfer/releases/latest/download/install.sh -o install.sh
bash install.sh --role master --user
```

To install as a system service, change the second line to `sudo bash install.sh --role master`. The installer prints the service name and paths. The installer's Docker Compose method supports Linux only; with Docker Desktop, use the console's Docker command to add Agents instead.

### Windows

Run in Administrator PowerShell:

```powershell
Invoke-WebRequest https://github.com/MoonWX/oss-transfer/releases/latest/download/Install.ps1 -OutFile Install.ps1
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\Install.ps1 -Role master
```

From mainland China, the script is also available at `https://moonwx.s3.cn-north-1.jdcloud-oss.com/oss-transfer/latest/Install.ps1`. After installation the output shows `Installation successful: master <version>`, the web console address, the service name (`OSSTransferMaster` or `OSSTransferAgent`), the paths and the log file. Run `Get-Help .\Install.ps1` for the options.

### FreeBSD

Run as root:

```sh
pkg install -y bash curl
curl -fsSL https://github.com/MoonWX/oss-transfer/releases/latest/download/install.sh -o install.sh
bash install.sh --role master
```

Sign in with the `admin` password printed by the installer.

## Download sources

The installer first tries JD Cloud's internal endpoint and, when it is reachable, downloads through it without determining the host's location (see [JD Cloud internal network](#jd-cloud-internal-network)). When the internal endpoint is not reachable, the installer downloads from GitHub by default, and switches to the JD Cloud OSS mirror when the host's public IP is in mainland China. If the preferred source is unreachable, it tries the other one. To determine the location, it queries `https://www.cloudflare.com/cdn-cgi/trace` and then `https://ipinfo.io/country`.

To skip the automatic detection, pass `--source github`, `--source jdoss` or `--source jdoss-internal` (`-Source` for `Install.ps1`) to specify the source directly. The installer then uses that source without probing the internal endpoint or detecting the location.

The mirror address `https://moonwx.s3.cn-north-1.jdcloud-oss.com/oss-transfer/latest/` always contains every file of the latest stable release, including `install.sh` and `Install.ps1`. Each version (prereleases included) has its own directory named `v<version>/`.

When the installer is saved as a file and run directly (rather than piped into the shell), it first looks for `manifest.tsv` or the platform archive for the current host in its own directory and the current directory. If found, it installs from those local files without downloading anything; if `--version` is specified, it must match the version of those files. Adding `--source github` or `--source jdoss` (`-Source` for `Install.ps1`) forces a download instead. See [offline installation](offline-install.md) for details.

Agents added from the console download the installer and packages from the Master by default and do not need internet access. The **Add node** dialog provides a **Download source** option above the native deployment commands, which can be changed to download from the public internet. From v4.1.46, that join command and the installer it runs each try JD Cloud's internal endpoint once and, when it is reachable, download everything through it; on a host that cannot reach the internal endpoint, the join takes two to four seconds longer. When the Master uses the official release packages, the option **JD Cloud internal (Beijing)** is also available, and the resulting join command accesses only the internal endpoint.

### JD Cloud internal network

Hosts in the JD Cloud cn-north-1 (Beijing) region can download the same files through the internal endpoint `https://moonwx.s3-internal.cn-north-1.jdcloud-oss.com/oss-transfer/`, which uses no public bandwidth and works even when the host cannot reach the public internet. From v4.1.46, automatic source selection tries this endpoint first and uses it when it is reachable, so these hosts need no extra option. On other hosts the attempt usually takes one to three seconds, after which the installer chooses a public source by location.

Earlier versions never use the internal endpoint automatically and need `--source jdoss-internal` (`-Source jdoss-internal` for `Install.ps1`). `install.sh` supports this option from v4.1.44; `Install.ps1` supports it from v4.1.45. With the option specified, the installer accesses only the internal endpoint.

The installer itself can also be fetched from the internal endpoint. When running through a pipe, place the options after `bash -s --`:

```bash
curl -fsSL https://moonwx.s3-internal.cn-north-1.jdcloud-oss.com/oss-transfer/latest/install.sh | sudo bash -s -- --source jdoss-internal
```

To upgrade, append `--upgrade --yes`.

## Install a specific or prerelease version

The installer installs the latest stable release by default. To install a fixed version, use `--version` (`-Version` for `Install.ps1`). A leading `v` is optional:

```sh
curl -fsSL https://github.com/MoonWX/oss-transfer/releases/latest/download/install.sh | sudo bash -s -- --version <version>
```

```sh
bash install.sh --role master --version <version>
```

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\Install.ps1 -Role master -Version <version>
```

The installer downloads the corresponding version from the GitHub release tagged `v<version>` or the mirror directory `oss-transfer/v<version>/`. Release notes and all files for each version are on [GitHub Releases](https://github.com/MoonWX/oss-transfer/releases).

Prereleases are installed the same way. Their version numbers take the form `X.Y.Z-beta.N`:

```sh
bash install.sh --role master --version <prerelease-version>
```

The installer verifies a prerelease exactly as it does a stable release: using the GitHub release digest for that tag or the versioned OSS manifest, never `latest`. Running the installer again with `--upgrade` and `--version` upgrades an existing installation to the specified version, including from a prerelease to the corresponding stable release. Agents added from the console download the same version as the Master.

For Docker Compose deployments, set the exact image tag in `.env`. The `latest` and `X.Y` tags follow stable releases only:

```dotenv
OSS_TRANSFER_IMAGE=moonwx/osstransfer:<version>
```

Prereleases are experimental. See [trying a prerelease](operations.md#try-a-prerelease) for online updates and returning to stable.

## Paths and ports

New native installations keep their programs, configuration and data under one root. Linux uses `/opt/oss-transfer` for system installations and `$HOME/.local/share/oss-transfer` for user installations. macOS defaults to `/Library/Application Support/OSS Transfer` (under the user Library with `--user`), FreeBSD to `/usr/local/lib/oss-transfer`, and Windows to `%ProgramData%\OSS Transfer`. Use `--root-dir` or `-RootDir` to install to a different disk. System registration files and the Unix CLI entry point remain outside that directory.

Default Linux locations:

| | Master | Agent |
| --- | --- | --- |
| Service | `oss-transfer-master` | `oss-transfer-agent` |
| Programs | `/opt/oss-transfer/master/bin` | `/opt/oss-transfer/agent/bin` |
| Configuration | `/opt/oss-transfer/master/config/service.json` | `/opt/oss-transfer/agent/config/service.json` |
| Data | `/opt/oss-transfer/master/data` | `/opt/oss-transfer/agent/data` |
| Service log | `/opt/oss-transfer/master/data/logs/service.log` | `/opt/oss-transfer/agent/data/logs/service.log` |
| Upgrade backups | `/opt/oss-transfer/master/backups` | `/opt/oss-transfer/agent/backups` |
| CLI | `/usr/local/bin/oss-transfer-cli` | `/usr/local/bin/oss-transfer-cli` |

On Windows the service names are `OSSTransferMaster` and `OSSTransferAgent`, and each role uses `bin`, `config`, `data` and `backups` under `%ProgramData%\OSS Transfer\<role>`; the CLI is `bin\oss-transfer-cli.exe`.

The default Master port is `1685`. In `install.sh`, use `--port 1785` to change it; in `Install.ps1`, use `-Listen '0.0.0.0:1785'`. Use `--install-dir`, `--config-dir` or `--data-dir` to specify individual locations, but these directories must not contain one another. Upgrades reuse the existing paths.

## Logs

Each service writes its log to `logs/service.log` in its own data directory (see the table above; the installer prints the path as `Log:`). Startup errors, task problems, comparison failures and the explanation when an Agent is removed all appear here. Agent logs are more detailed: the start and end of each child task attempt with its counts, the first failed objects in each attempt, storage retries during outages, and changes to the connection with the Master. See [monitoring and logs](operations.md#monitoring-and-logs) for details.

The two most common commands for viewing logs:

```sh
sudo tail -n 100 /opt/oss-transfer/master/data/logs/service.log
sudo tail -f /opt/oss-transfer/agent/data/logs/service.log
```

systemd records only the start, stop, failure and exit status of the service:

```sh
sudo systemctl status oss-transfer-agent
sudo journalctl -u oss-transfer-agent --since today
```

The log file grows indefinitely; the service does not rotate it. Because the service writes by appending, `logrotate` with `copytruncate` works without restarting the service. Online update logs also go to the same file. For what to watch in the logs, see [monitoring and logs](operations.md#monitoring-and-logs).

## Upgrade

In most cases an online upgrade from the console is sufficient: update the Master under **Tools > Software updates**, then update the Agents under **Execution nodes > Software updates** (see [software updates](operations.md#software-updates)). Use the installer instead when: the first upgrade of an installation that cannot update online, the host has no internet access (see [offline installation](offline-install.md#upgrade-and-reinstall)), or a version other than the latest is needed.

To upgrade with the installer, run it on each host, starting with the Master:

```sh
curl -fsSL https://github.com/MoonWX/oss-transfer/releases/latest/download/install.sh | sudo bash -s -- --upgrade --yes
```

`--upgrade` finds the native services installed on the host, backs up each one, installs the new version and confirms that it starts. Add `--role master` or `--role agent` to upgrade only one of them, or `--version` to specify a version. Running the one-line installation command without options on a host that already has an installation also prompts whether to upgrade. On Windows, add `-Upgrade` to the installation command.

On success, each service displays `=== master <version> · Installed successfully ===` (or `agent`). If the new version fails to start, the installer restores the previous version and keeps the backup (see [recover from a failed upgrade](operations.md#recover-from-a-failed-upgrade)).

Running the same version again on a complete, running installation makes no changes. In interactive mode the installer asks whether to reinstall; with `--yes` it prints `… is already v… and running; nothing was changed. Add --force to reinstall it.` and exits with status 0. When no installation changed, the output ends with `=== Nothing changed ===`. Add `--force` to reinstall. Missing or damaged parts (programs, service definitions, CLI, Agent packages) are repaired without `--force`. `Install.ps1` still always reinstalls the same version; it now has `-Force`, which only allows installing a release older than the one recorded in `install.json`.

The installer does not silently install a version older than the one that last used the installation's data. For example, data last used by a prerelease may be newer than the default latest stable release. In interactive mode the installer warns and asks (the default is no); with `--yes` it stops without making any changes. On Windows, `Install.ps1` asks interactively, refuses with `-Yes`, and names `-Version` and `-Force`. Its confirmation prompt and the `-Upgrade` listing show the installed version. Windows uses `install.json` as the installed-version record. Use `--version` (or `-Version` on Windows) to specify a newer version; add `--force` (or `-Force`) only if you truly need the older version.

Before an interactive installation begins, the installer lists what it will install and asks `Install? y / n`: the role (and whether a local Agent is included), the version, the program and data directories, the service name, and for a new Master the listen address. The version line notes any prerelease status and the version being replaced.

Before upgrading an existing cluster, read [what changes with v4.1.42](operations.md#upgrading-to-v4142).

## Reinstall without losing data

Run the installer again. If you changed `--root-dir`, use the same value. The installer recognizes the retained service configuration and data, restores missing programs or service definitions, and reuses the Agent identity. Installations in the older directory layout continue to use their original paths.

If a previous uninstall used `--uninstall --keep-data`, run the command printed at the end of the uninstall. It includes the version that was last used (`--version`), the role and any non-default paths, for example `bash install.sh --role agent --version <version>`.

What must be preserved: each role's `config` directory and the entire `data` directory, including the key file (`master.db.key` or `agent.db.key`). The key and the database are paired; neither works without the other. If the configuration or key is missing, the installer stops without creating an empty replacement. Source files, destination files and shared mounts are independent of these application directories. To migrate an installation to another host, see [backup and restore](operations.md#backup-and-restore).

For an unattended native Master installation, use `--with-agent` or `--without-agent`; on Windows use `-WithAgent` or `-WithoutAgent`. An existing local Agent is reused only if it belongs to that Master.

## Uninstall

Before removing an Agent, export any task reports and comparisons you need, then [remove the node](operations.md#remove-a-node) on the Master. Before removing a Master, stop transfers and back up the database, matching key and configuration. Handle each host separately.

A full uninstall removes the selected role’s local database, key, logs and managed backups. Preview the scope first. Keep the data if you plan to reinstall or recover the service. The scripts leave migration buckets, source and destination files and external queues intact. Keep business data outside the internal state directory.

### Linux, macOS and FreeBSD

Select uninstall from the `bash install.sh` menu or run the saved script offline. Preview the files for one role first.

```sh
sudo bash install.sh --uninstall --role agent --dry-run
```

After reviewing the plan, omit `--dry-run`. To retain identity and tasks, run `sudo bash install.sh --uninstall --role agent --keep-data`.

| Option | Effect |
| --- | --- |
| `--role master` or `--role agent` | Select one role. If omitted, review all local installations in the plan. |
| `--dry-run` | Display the plan without stopping services or deleting files. |
| `--keep-data` | Keep the configuration, the data directory and the upgrade backups, so that the installation can be restored later with the same identity, tasks and settings. The installed version is recorded in `installed-version` beside the retained `service.json`, and the output ends with the command to reinstall. If you plan to reinstall an Agent, do not remove it on the Master. |
| `--yes` | Do not ask for confirmation. Required when there is no terminal. |
| `--service-name`, `--root-dir`, `--install-dir`, `--user` | Select an installation with a custom name or location, or a macOS user service. |

`--uninstall` cannot be combined with installation options, and `--keep-data` must be used with `--uninstall`.

After confirmation, the installer stops the selected services and checks ownership before removing files. It stops if ownership cannot be verified.

The selected roles and retention options determine which files are removed.

- Service definitions, binaries, installation records and a CLI no longer shared by another installation.
- On a full uninstall, configuration, recognized state files and backups for that service.
- After the last native installation is fully removed, CLI sessions and preferences in the profiles covered by the installer.

A shared CLI, backups for other services, symbolic links and unrecognized files are retained. Inspect any remaining directories listed by the installer.

### Docker Compose installations made by the installer

```sh
sudo bash install.sh --uninstall --method compose --role agent --dry-run
```

Check the project directory and data path, then omit `--dry-run`. The script runs `docker compose down` for the recorded project and removes its project files. Use `--keep-data` to retain state. Shared images and unrelated containers are preserved.

### Agents started with the console's Docker command

An Agent started with `docker run` from **Add node > Docker** has no installer. After removing the node on the Master, delete its container and data volume. The names are in the original join command, for example:

```sh
docker rm -f oss-transfer-agent-1a2b3c
docker volume rm oss-transfer-agent-1a2b3c-data
```

Agents added this way before v4.1.42 use `oss-transfer-agent` and `oss-transfer-agent-data`. For your own Compose projects, see [Docker Compose](docker-compose.md).

### Windows

Run the installer from an elevated PowerShell session. For a custom installation, use the original `-RootDir`, `-InstallDir` or `-ServiceName`.

```powershell
.\Install.ps1 -Uninstall -Role agent -DryRun
```

After reviewing the plan, omit `-DryRun`. Use `-KeepData` to retain configuration, database, key and upgrade backups. `-Yes` skips confirmation. Removal stops if the service executable or configuration path differs from its installation record.

### Manually started processes

Preview from the launcher directory. Supply the original `--data` directory if you used one at startup.

```sh
bash install.sh run agent uninstall --dry-run
```

After reviewing the plan, omit `--dry-run`. Substitute `master` to remove the Master. Use `--keep-data` for a future reinstall. The script verifies and stops the selected process, removes its binary and removes the adjacent CLI after the last role. Remove any custom startup entries separately. Administrators manage downloaded media, scripts and independent queue services separately.

## Queue component

On Linux and macOS hosts with amd64 or arm64 processors, `install.sh` extracts `oss-transfer-queue` from the matching CLI, verifies it and places it beside the native Master during installation and upgrades. Agent-only installs skip this step. Tasks still use the built-in queue by default. The installer does not deploy a broker such as Kafka or start a standalone receiver.

If the console reports a missing queue component, run the new installer on the Master host and choose **Install queue component**. Alternatively, run the command below. It uses local files only, requires no restart and leaves tasks and connection settings intact.

```sh
sudo bash install.sh --install-queue
```

For a macOS user service, run `bash install.sh --user --install-queue`. For a custom root, pass the original `--root-dir`. If the host has several Masters, select one with `--service-name` or `--install-dir`. Repeating the command leaves a matching component in place. A normal upgrade also restores a missing component.

Starting with v4.1.51, the CLI in supported release packages includes the component. If the installed CLI is missing or mismatched, use `--cli-path` to specify an `oss-transfer-cli` that matches the Master version, commit and platform. Check and back up any unrecognized file at the destination before moving it. Uninstall removes only a component whose checksum still matches the installation record.

### Manual deployment and standalone receivers

For a manual deployment, Windows installation or standalone receiver, verify the platform package and run the following commands from its extracted directory. Use a new output directory.

```sh
./oss-transfer-cli queue export ./queue
cd queue
shasum -a 256 -c SHA256SUMS
```

Linux also supports `sha256sum -c SHA256SUMS`. On Windows run `.\oss-transfer-cli.exe queue export .\queue` and compare `Get-FileHash -Algorithm SHA256` output with the manifest. Export works offline and leaves services stopped or running as they were.

To install the component manually, place `oss-transfer-queue` (`oss-transfer-queue.exe` on Windows) beside the Master executable. Give the service account execute permission and restrict write access to administrators. Replace the component during manual upgrades. Deploy receivers on separate hosts as needed. See [receiver groups](../eventqueue/receiver/README.md) for load balancing, credentials and replicas.

Before removing a manually deployed component, disable its notifications and drain its queue. Stop the service instance before removing its configuration, credentials and route cache. Keep binaries and service templates that other instances still use.

## Install the CLI on another computer

Every release archive contains the CLI. To manage a cluster remotely from a workstation, download the archive for the target platform, verify the checksum and extract `oss-transfer-cli`. For Linux amd64, to download the latest stable release:

```sh
p=linux-amd64
curl -fLO "https://github.com/MoonWX/oss-transfer/releases/latest/download/oss-transfer-$p.tar.gz"
curl -fLO "https://github.com/MoonWX/oss-transfer/releases/latest/download/SHA256SUMS"
grep " oss-transfer-$p.tar.gz\$" SHA256SUMS
sha256sum "oss-transfer-$p.tar.gz"
```

The two checksums must be identical (on macOS, use `shasum -a 256`). From mainland China, replace the GitHub address with `https://moonwx.s3.cn-north-1.jdcloud-oss.com/oss-transfer/latest`. Archive names are listed in [offline installation](offline-install.md#1-prepare-the-files); Apple Silicon uses `darwin-arm64`. On Windows, extract `oss-transfer-cli.exe` from `oss-transfer-windows-amd64.zip`.

The CLI version should match the Master. When the Master is not on the latest stable release, replace `latest/download` in the GitHub URL with `download/v<version>`, or replace `latest` with `v<version>` in the mirror URL.

After verification, extract and install:

```sh
tar -xzf "oss-transfer-$p.tar.gz"
sudo install -m 755 "oss-transfer-$p/oss-transfer-cli" /usr/local/bin/oss-transfer-cli
```

Then connect to the Master and verify:

```sh
oss-transfer-cli --version
oss-transfer-cli config set master http://10.0.0.5:1685
oss-transfer-cli login
oss-transfer-cli task list
```

`--version` prints `OSS Transfer CLI v<version>` and build information. `login` signs in as `admin` by default (add `--username` for another account), asks for the password without echoing it, and on success prints `Logged in to … (user admin)`. For scripting and more options, see [CLI](cli.md#connect-to-a-master).

## Reverse proxy

The application should be deployed at the domain root, for example `https://transfer.example.com/`. Add the following to the NGINX server block for that domain:

```nginx
client_max_body_size 16m;

location / {
    proxy_pass http://127.0.0.1:1685;
    proxy_set_header Host $http_host;
    proxy_read_timeout 60s;
}
```

`client_max_body_size` must allow at least about 8 MiB, because Agents send up to 8 MiB per request and NGINX allows only 1 MiB by default. `proxy_read_timeout` must be longer than 25 seconds, the maximum hold time for an Agent's poll request. Subpaths such as `/transfer/` are not supported. When adding an Agent, choose a Master address that the Agent can reach; the browser may access the Master through the reverse proxy while the Agent uses a private IP. For TLS certificates and HTTPS Master addresses, see [security](security.md).
