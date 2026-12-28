# 离线安装

[English](offline-install.md)

如果目标主机无法访问公网，需要在一台联网的机器上下载安装文件，拷贝到目标主机后再安装。本页完整说明这一流程：准备文件、安装 Master、添加执行节点（Agent），以及后续的升级和重装。各主机之间的网络要求见[规划](planning.zh-CN.md)。执行节点需要能访问 Master，也需要能访问任务中用到的存储端点。

## 1. 准备安装文件

在一台联网的机器上，将发布文件下载到同一个文件夹。下载地址有两个，内容完全一样。一个是京东云 OSS，最新正式版的固定地址：`https://moonwx.s3.cn-north-1.jdcloud-oss.com/oss-transfer/latest/<文件名>`，下载特定版本时将 `latest` 替换为 `v<版本号>`。另一个是 [GitHub Release](https://github.com/MoonWX/oss-transfer/releases) 中的附件。

Linux、macOS 和 FreeBSD 主机只需 `install.sh` 和本机平台包。建议一并下载同一版本的 `manifest.tsv`，用于核对压缩包，并向其他平台的执行节点分发文件。下面以 Linux amd64 为例。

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

如果还有其他平台的机器，把对应的压缩包也一起下载。每个平台只需要一份。

| 目标主机 | 压缩包 |
| --- | --- |
| Linux amd64 | `oss-transfer-linux-amd64.tar.gz` |
| Linux arm64 | `oss-transfer-linux-arm64.tar.gz` |
| macOS | `oss-transfer-darwin-amd64.tar.gz` 或 `oss-transfer-darwin-arm64.tar.gz` |
| FreeBSD | `oss-transfer-freebsd-amd64.tar.gz` 或 `oss-transfer-freebsd-arm64.tar.gz` |
| Windows | `oss-transfer-windows-amd64.zip` 或 `oss-transfer-windows-arm64.zip` |

Apple Silicon 对应 `arm64`。Linux 还有 `armv7`、`riscv64` 和 `loong64` 的包，命名方式一样。

`manifest.tsv` 可选，记录整个压缩包的大小和 SHA-256。只有压缩包时，脚本核对包内的 `VERSION`、平台和 `SHA256SUMS`，再检查 Master、Agent 和 CLI。包内校验可以发现文件损坏，无法单独证明来源。若已从可信渠道另行取得压缩包的 SHA-256，可使用 `--package 文件路径 --sha256 摘要`，校验失败时停止安装。

需要为其他平台的执行节点离线分发程序时，请同时准备同一版本的 `manifest.tsv` 和对应平台的压缩包，使用 `--package-dir` 指定整个目录。

在 Windows 主机直接安装时，请单独准备 `Install.ps1` 和对应的 Windows ZIP 包。

## 2. 拷贝并安装 Master

将文件夹拷贝到离线主机，在该目录打开终端。保留平台压缩包的原文件名，无需解压。在 Linux 上运行下面的命令。

```bash
bash install.sh
```

脚本先检查自身所在目录，再检查当前目录。可用 `--package-dir 目录` 指定发布文件夹，也可以直接指定一个压缩包，路径包含空格时请加引号。

```bash
sudo bash install.sh --role master --package "/mnt/usb/oss-transfer-linux-amd64.tar.gz"
```

若只带了 `install.sh`，默认下载源不可达时，脚本会查找本机已安装或保留数据的 Master 和 Agent 缓存。加 `--offline` 可跳过下载源探测。没有可用缓存时，脚本列出所需文件、下载地址和保存路径。在提示处输入压缩包路径，或把文件放到指定位置后按回车。

脚本会显示复用的版本。离线时无法确认它是否为最新版本。指定 `--version` 时只接受匹配的安装包。升级到其他版本时，请携带该版本的压缩包。自定义安装目录请沿用原来的 `--root-dir` 或 `--install-dir`。

选择 **Master + 本机 Agent**，确认安装。本机执行节点会自动加入集群，完成后脚本显示访问地址和初始密码。只安装 Master 时选择 **自定义安装**。

Linux 没有 systemd 时，脚本自动在后台运行。普通用户首次安装到自己的主目录，无需 sudo。主机重启后，使用安装时的账号运行 `bash install.sh start` 即可。安装包可以移走，请保留脚本。使用 `bash install.sh status` 查看状态。详见[后台模式](install.zh-CN.md#没有-systemd-的-linux-主机)。

打开 `http://<master-ip>:1685`，用 `admin` 和初始密码登录，设置一个至少 8 个字符的新密码。其他检查项见[检查安装结果](install.zh-CN.md#检查安装结果)。

下文的 `sudo` 示例适用于系统安装。Linux 用户安装请去掉 `sudo` 并保留 `--user`。macOS 用户服务也采用 `--user`。FreeBSD 请使用 root。Windows 在拷贝后的文件夹中打开管理员 PowerShell。

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\Install.ps1 -Role master
```

## 3. 添加执行节点

打开控制台的 **执行节点 → 添加节点**，填写节点名称和该节点能访问的 Master 地址，点击 **生成加入指令**。复制对应系统的命令，在执行节点主机上运行。Linux、macOS 和 FreeBSD 的命令形如 `curl -fsSL '<链接>' | bash`，以 root 或可使用 `sudo` 的用户运行。窗口中显示“下载来源：本 Master，新节点无需访问公网。”

该命令从 Master 获取安装脚本和程序包，启动执行节点并加入集群。节点在 **执行节点** 页面显示为在线后，即可用它创建迁移任务。Docker 执行节点需要先在主机上导入镜像，做法见最后一条注意事项。

Master 能联网时会按需补齐其他平台的包。如果需要执行节点自行从公网下载，在添加节点窗口的 **下载来源** 中选择 **公网（自动选择）**。

已有 Agent 要[更换 Master](install.zh-CN.md#更换-agent-所属的-master) 时，先停止旧任务，使用新 Master 提供的加入指令。无法直接下载安装脚本时，将与新 Master 配套的安装脚本、校验清单和平台包放在同一目录，运行 `bash install.sh`，选择“重新加入或切换集群”，粘贴邀请链接。后台模式先选择“更多”。Windows 运行 `Install.ps1` 选择对应菜单。安装包可离线获取，核对节点和加入集群仍需访问新 Master。确认切换后保留原数据，新集群无法接续旧任务。

## 升级和重装

离线主机无法使用控制台中的 **版本更新**，因为它需要从 GitHub 或京东云 OSS 下载。升级方法与安装时类似：按第 1 步准备新版本的文件夹，拷贝到需要升级的每台主机上。

升级前先停止正在运行的任务。先升级 Master，再逐台升级执行节点。在新文件夹中执行：

```bash
sudo bash install.sh --role master --upgrade --yes
# 在各台执行节点主机上执行：
sudo bash install.sh --role agent --upgrade --yes
```

如安装文件与脚本不在同一目录，用 `--package-dir` 指定安装文件目录。在 Windows 上沿用原安装命令并加上 `-Upgrade`。升级执行节点时指定 `-Role agent`。

升级保留原有的配置、任务和节点身份。升级完成后，确认各节点均在线且版本一致，再继续任务。v4.1.42 有一些功能要求执行节点也升级到 v4.1.42，详见[升级到 v4.1.42](operations.zh-CN.md#升级到-v4142)。对安装完整、运行正常的系统重复安装同一版本，如果不加 `--force`，不会做任何更改。

删除程序后重装，保留原配置和完整数据目录即可，不要遗漏 `.db.key` 文件。重新运行安装命令，使用过自定义目录时填写原路径。详见[重装说明](install.zh-CN.md#重装且不丢失数据)。卸载也可以离线执行：`sudo bash install.sh --uninstall --role agent` 不下载任何内容（见[卸载](install.zh-CN.md#卸载)）。

## 注意事项

- Linux 离线原生安装需要 Bash 4.2 及以上版本、tar、gzip、SHA-256 工具和常用 Unix 命令。后台模式需要可读的 `/proc`。无须为本地安装额外安装 systemd 或 curl。FreeBSD 在断网前执行 `pkg install -y bash curl`。
- 所有包必须来自同一版本。Master 离线时，缺少的执行节点平台包需要补充到原安装文件夹，再按上面的 Master 升级命令导入，这会重启 Master。
- 邀请有有效期，只能使用一次。过期后重新生成即可。
- 升级成功后，临时备份会自动删除；失败时脚本尝试恢复并保留备份。如果计划降级，应提前另做备份，见[备份与恢复](operations.zh-CN.md#备份与恢复)。
- 使用 Docker Compose 时，预先安装 Docker 和 Compose，将同版 `manifest.tsv` 或平台压缩包放在脚本旁，用 `docker load -i 镜像文件` 导入同版镜像。运行 `sudo bash install.sh --method compose --offline`，脚本不会下载组件或拉取镜像。镜像缺失或提交号不匹配时停止安装。详见 [Docker Compose](docker-compose.zh-CN.md)。
