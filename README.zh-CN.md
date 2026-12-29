# OSS Transfer

[English](README.md)

OSS Transfer 是分布式迁移工具，支持 S3 兼容存储之间的迁移、本地上传和下载，以及公开 URL 清单导入。

Master 提供控制台、API 和调度服务。执行节点（Agent）部署在靠近数据的主机上，负责扫描和传输。

![迁移任务页面：一个任务正在两个节点上执行，另外两个已完成](docs/images/overview.zh-CN.png)

## 功能
支持对象存储之间的迁移、本地上传和下载，也可以通过公开 URL 清单把文件传入存储桶。按桶、前缀、单个对象或清单选定范围，再用多条包含和排除规则筛选。**复制任务** 可以沿用原任务的配置，提交前仍可修改。

一个任务可以分配给多个执行节点，工作量均衡分配，[大对象](docs/operations.zh-CN.md#大对象)拆成分片并行传输。任务开始运行后随时可以[添加或移出节点](docs/operations.zh-CN.md#调整任务的执行节点)，运行中也可以调整带宽和请求速率的上限。存储服务限流时，执行节点[自动降速](docs/operations.zh-CN.md#存储限流)。

一次性迁移默认跳过同名对象。也可以全部覆盖、按变化覆盖或只在大小不同时覆盖。大小相同的改写可能漏传，切换前可用[对象比对](docs/operations.zh-CN.md#对象比对)核验内容。

对象存储源支持[持续同步](docs/operations.zh-CN.md#持续同步)。首次扫描后，按事件复制新增和改写的对象，按周期扫描补漏。源端删除不会删除目标对象。使用内置队列即可开始，需要在 Master 停机期间接收通知时，可部署[独立接收器](eventqueue/receiver/README.zh-CN.md)和外部持久队列。

在线更新失败时自动回滚，存储凭证（AK/SK）加密保存，管理页面和命令行支持中文、英文、日文。

## 架构

```text
  Browser / oss-transfer-cli
             |
             | HTTP :1685
             v
  +--------------+    long poll    +-----------+       +------------------+
  |    Master    | <-------------- |  Agent A  | <---> |  Object storage  |
  | console, API | <-------------- |  Agent B  | <---> |  or local files  |
  |  scheduling  |    heartbeat    |    ...    |       |                  |
  +--------------+                 +-----------+       +------------------+
```

执行节点主动连接 Master，通过长轮询和心跳保持通信，所以 Master 不需要能访问执行节点的网络。数据只在执行节点和存储之间传输，不经过 Master。Master 只负责调度，不接触数据。

## 快速开始

正式迁移前，建议先读一遍[规划迁移](docs/planning.zh-CN.md)，了解执行节点部署在哪里、需要开放哪些端口、密钥需要哪些权限。HTTPS 和凭证安全见[安全说明](docs/security.zh-CN.md)。

Linux 上用一条命令安装 Master 和本机执行节点。有 systemd 的主机还支持控制台在线升级。macOS、Windows、FreeBSD 和自定义目录见[安装选项](docs/install.zh-CN.md)，无法联网的主机见[离线安装](docs/offline-install.zh-CN.md)。

主机上有 Docker 时，也可以用 Docker Compose 部署，macOS 和 Windows 的 Docker Desktop 同样适用。第 1 到 3 步按 [Docker Compose](docs/docker-compose.zh-CN.md) 操作，然后从第 4 步继续。

没有 systemd 时，`install.sh` 自动在后台运行服务。主机重启后，用安装时的账号执行 `bash install.sh start`。已有解压目录也可以[手动运行](#手动运行不依赖-systemd-和-docker)。

### 1. 安装 Master

```sh
curl -fsSL https://github.com/MoonWX/oss-transfer/releases/latest/download/install.sh | sudo bash
```

在中国大陆可以使用镜像：

```sh
curl -fsSL https://moonwx.s3.cn-north-1.jdcloud-oss.com/oss-transfer/latest/install.sh | sudo bash
```

首次运行选择 **Master + 本机 Agent**，确认安装即可。本机执行节点会自动加入集群。单独安装 Master、修改端口或选择 Docker Compose 时，选择 **自定义安装**。使用管道传参时，在 `bash` 后加 `-s --`。下面的命令安装指定版本，跳过交互询问。

```sh
curl -fsSL https://github.com/MoonWX/oss-transfer/releases/latest/download/install.sh | sudo bash -s -- --role master --with-agent --version <版本号> --yes
```

首次安装的默认端口为 `1685`，root 的默认目录为 `/opt/oss-transfer/`。

安装完成后，输出的最后几行大致如下：

```text
=== Master 和本机 Agent 安装成功 ===
本机 Agent 已加入集群。
访问地址: http://10.0.0.5:1685
初始管理员: admin
初始密码: <随机密码>
```

单独安装 Master 时，首行为 `=== master <版本号> · 安装成功 ===`。安装失败时，按提示检查日志，解决问题后重新执行安装命令。系统服务可用 `sudo systemctl status oss-transfer-master` 查看，后台进程可用 `bash install.sh status` 查看。

### 2. 登录

打开上一步给出的访问地址，用 `admin` 和初始密码登录，然后设置新密码：至少 8 个字符，不能是常见密码，也不能与用户名或初始密码相同。

登录后，**操作说明**（以及空的概览页）中列出了接下来的步骤：添加执行节点、添加存储连接、创建迁移任务、执行与查看结果。如果页面无法打开，通常是防火墙未放行 1685 端口（见[网络](docs/planning.zh-CN.md#网络与防火墙)）。忘记密码见[重置管理员密码](docs/operations.zh-CN.md#重置管理员密码)。

### 3. 添加执行节点

如果安装 Master 时已包含本机执行节点，并且一个节点已能满足需要，这一步可以跳过。否则打开 **执行节点** 页面，点击右上角的 **添加节点**。

![执行节点页面，红框标出“添加节点”按钮](docs/images/add-node.zh-CN.png)

填写节点名称，在 **Master 地址（Agent 需能访问）** 中填写执行节点能访问到的 Master 地址。同一内网填写内网 IP 即可，浏览器仍可使用公网地址或反向代理。点击 **生成加入指令**，窗口有四个页签：Linux / macOS / FreeBSD、Windows、Docker 和手动运行，最后一个适用于没有 systemd 也不使用 Docker 的主机。

<p align="center"><img src="docs/images/join-command.zh-CN.png" width="720" alt="添加节点窗口，红框标出加入命令和“复制指令”按钮"></p>

点击 **复制指令**，到执行节点的主机上运行。原生命令的形式是 `curl -fsSL '…' | bash`，以 root 运行，或者用可以 `sudo` 的账号运行。Windows 在管理员 PowerShell 中运行。窗口中的 **下载来源** 默认是 Master 本身，也可以改为公网；位于京东云华北-北京地域的主机可以选择 **京东云内网（华北-北京）**。指令只能使用一次，30 分钟后过期。

已有 Agent 需要[更换 Master](docs/install.zh-CN.md#更换-agent-所属的-master) 时，先停止旧任务，再在原主机运行新 Master 生成的加入指令。核对地址并确认切换后，安装器会保留原数据，新节点沿用原服务名和目录。新集群无法继承旧任务和进度。

安装器最后输出 `=== agent <版本号> · 安装成功 ===`。回到 **执行节点** 页面，几秒内该节点会显示为在线。如果未出现，先确认执行节点能访问 Master 地址（尝试 `curl http://10.0.0.5:1685/`）。指令过期或已使用过，重新生成即可。

### 4. 添加存储连接

在 **存储连接** 页面点击 **添加连接**，分别添加源端和目标端。先确认至少有一个在线的执行节点，因为连接检查在执行节点上执行。

![存储连接页面，红框标出“添加连接”按钮](docs/images/storage.zh-CN.png)

| 字段 | 填写内容 |
| --- | --- |
| 连接名称 | 简短的名称，例如 `source`；CLI 中把存储桶写成 `source/存储桶` |
| Endpoint | `http://` 或 `https://` 加主机和可选端口，不带路径：`https://s3.example.com` 或 `http://10.0.0.5:9000` |
| Access Key、Secret Key | 具备本次迁移所需[权限](docs/planning.zh-CN.md#存储权限)的密钥 |
| 寻址方式 | **自动（推荐）** |
| 签名版本 | **默认（Signature V4）**；只有存储要求时才选 V2 |
| 保存时验证访问权限 | 保持开启 |

寻址方式选择“自动”即可。Endpoint 带端口、使用 IP 地址、`localhost` 或不含点的名称时，自动采用 Path-style（`http://endpoint/bucket/key`）。以 `.internal`、`.local`、`.lan` 结尾的也一样。大多数自建 S3（MinIO、Ceph、SeaweedFS）都属于这种情况。其他情况采用 Virtual-hosted（`https://bucket.endpoint/key`），例如 AWS 和各家云服务的域名。表单上显示当前 Endpoint 实际使用的寻址方式。

管理页面没有区域字段。如果存储需要指定签名区域，运行 `oss-transfer-cli storage update <连接名> --region <区域>`。

保存成功后，卡片上显示寻址方式，例如 **自动 · Path-style**，点击 **测试连接** 可以查看它列举了哪个存储桶中的对象。保存失败时，表单上显示原因和建议，点击 **显示原始错误** 查看详情。存储桶域名无法解析时，尝试 **改用 Path-style**。只授权到单个存储桶的密钥，保存后会有警告，用 **测试连接 → 检查指定存储桶** 检查该存储桶即可（见[只授权到单个存储桶的密钥](docs/planning.zh-CN.md#只授权到单个存储桶的密钥与连接检查)）。

### 5. 创建迁移任务

在 **创建迁移** 中设置任务。

1. 选择源端和目标端。URL 清单每行填写公开 HTTP(S) 地址和目标 Key，中间用制表符分隔。
2. 选择存储连接和桶。没有列桶权限时可以直接填写桶名。涉及本地文件时，填写执行节点上的路径并完成预检。
3. 选择执行方式和覆盖策略。按需添加筛选规则，在 **迁移选项** 中设置节点、限速和分发方式。
4. 创建持续同步任务时，先选择事件接入方式。使用回调时点击生成地址，按存储服务的要求配置通知并保管好密钥，再提交任务。

![迁移源、迁移目标和对象筛选](docs/images/create.zh-CN.png)

上传本地文件时，执行节点需要源目录的读权限。下载到本地时，需要目标目录的写权限。目标目录不可写时，预检会给出提示。

### 6. 查看进度

**迁移任务** 列表显示当前速度。扫描完成且进度稳定后，列表和详情会显示预计剩余时间。打开任务详情，可停止、继续、调整限速，或在 **传输统计** 下查看速度、已迁移对象数和请求速率。曲线可回看最近 24 小时，Master 重启后保留已保存的记录。

<p align="center"><img src="docs/images/task-detail.zh-CN.png" width="480" alt="任务详情与传输趋势"></p>

任务结束后，检查状态是否为 **已完成**，以及是否有对象失败。有对象失败时，任务详情中会显示主要原因，在 **异常记录** 页面重试即可，已完成的对象不会重复传输。点击 **导出任务报告** 下载一个 ZIP，其中包含每个对象的处理结果。

### 7. 验证结果

任务显示“已完成”，并不代表目标端的数据与源端完全一致。“已完成”只说明扫描到的对象都处理过了，而默认的“跳过同名对象或文件”只按名称判断，不比较内容。正式切换前，建议至少做一次元数据比对。

点击任务详情中的 **比对源和目标**，核对沿用的端点、范围和筛选条件。也可以在 **运维工具 → 对象比对** 中单独发起比对。

<p align="center"><img src="docs/images/comparison.zh-CN.png" width="720" alt="对象比对结果，红框标出按结果筛选和导出全部差异按钮"></p>

比对结果会列出缺失、不一致和目标端多余的对象。选择 **忽略目标端多出的对象** 时，仅检查源端范围。该选项不会删除任何数据。

**仅比较大小** 适合快速检查，但会漏掉同大小的改写。对象存储之间还可比较元数据。需要核对内容时使用 SHA-256，比对会读取两端数据，可能产生请求和流量费用。

比对和迁移任务共用执行节点的限速配额，比对结果保存在执行节点上。如果之后移除了该节点，结果将无法读取。

## Docker Compose

Master 用 `docker-compose.yml` 运行，管理页面中的 **Docker** 加入指令以容器方式运行执行节点，不需要 root，macOS 和 Windows 上的 Docker Desktop 同样适用：

```sh
mkdir oss-transfer && cd oss-transfer
curl -fSL https://raw.githubusercontent.com/MoonWX/oss-transfer/main/docker-compose.yml -o docker-compose.yml
curl -fSL https://raw.githubusercontent.com/MoonWX/oss-transfer/main/.env.example -o .env
docker compose pull master
docker compose up -d master
docker compose logs master
```

日志中有 `admin` 的初始密码。Docker Desktop、容器中的执行节点如何连接 Master（`host.docker.internal`）、目录挂载、日志、在容器中使用 CLI、更新和删除，均在 [Docker Compose](docs/docker-compose.zh-CN.md) 中说明。

## 手动运行（不依赖 systemd 和 Docker）

没有 systemd 或 Docker 时，也可以用 `install.sh run` 管理解压后的程序。它会记录日志，并在程序异常退出后自动重启。

<p align="center"><img src="docs/images/manual-run.zh-CN.png" width="720" alt="添加节点窗口的手动运行页签，红框依次标出页签、运行方式、命令和复制邀请链接按钮"></p>

1. 下载平台包，解压后将同一版本的 `install.sh` 放在程序旁。

   ```sh
   curl -fLO https://github.com/MoonWX/oss-transfer/releases/latest/download/oss-transfer-linux-amd64.tar.gz
   tar -xzf oss-transfer-linux-amd64.tar.gz && cd oss-transfer-linux-amd64
   curl -fLO https://github.com/MoonWX/oss-transfer/releases/latest/download/install.sh
   ```

   在中国大陆，将这两个地址中的 `https://github.com/MoonWX/oss-transfer/releases/latest/download/` 替换为京东云 OSS 镜像 `https://moonwx.s3.cn-north-1.jdcloud-oss.com/oss-transfer/latest/`；位于京东云华北-北京地域的主机可以使用内网地址 `https://moonwx.s3-internal.cn-north-1.jdcloud-oss.com/oss-transfer/latest/`。

2. 启动 Master，输出中有 `admin` 的初始密码：

   ```sh
   bash install.sh run master start
   ```

3. 在控制台 **执行节点 → 添加节点** 或用 `./oss-transfer-cli agent invite --master-url http://<Master IP>:1685` 生成邀请，复制邀请链接（`…/api/agents/bootstrap/<令牌>`），到要加入的主机上运行：

   ```sh
   bash install.sh run agent start --join-url 'http://<Master IP>:1685/api/agents/bootstrap/<令牌>'
   ```

   控制台的 **手动运行** 页签提供脚本和直接运行程序的命令，**复制邀请链接** 只复制链接。日常启动无需 `--join-url`。重新加入或更换 Master 时，用 `bash install.sh run agent restart --join-url '<新邀请链接>'`。脚本先核对节点身份，切换集群前需要单独确认。直接运行二进制程序不会自动切换集群。

运行 `bash install.sh run --help` 查看手动运行命令。

| 选项 | 默认值 | 说明 |
| --- | --- | --- |
| `--data 目录` | `<脚本目录>/data/<角色>` | 数据目录，日志在其中的 `logs/service.log`。每次都要使用同一个目录 |
| `--listen 地址:端口` | 首次启动为 `0.0.0.0:1685`，之后复用上一次成功的地址 | 仅 Master：监听地址。脚本会输出完整的监听地址。运行中的 Master 不接受新的 `--listen`，请用 `restart --listen` |
| `--join-url 链接` | 无 | 仅 Agent，首次启动时必填：邀请链接，末尾的 `?lang=…` 会自动去掉 |

`status` 只有在程序本身运行时才显示“正在运行”。程序反复退出时显示“正在重启”。被 Master 移除的 Agent 以状态码 78 退出，脚本不再重启它。

也可以不用脚本，直接运行程序：

```sh
./oss-transfer-master --listen 0.0.0.0:1685 --data-dir /data/oss-transfer/master
./oss-transfer-agent --join-url 'http://<Master IP>:1685/api/agents/bootstrap/<令牌>' --data-dir /data/oss-transfer/agent   # 首次
./oss-transfer-agent --data-dir /data/oss-transfer/agent                                                                   # 之后
```

| 程序 | 参数 | 说明 |
| --- | --- | --- |
| `oss-transfer-master` | `--listen` | 监听地址；首次启动默认 `:1685`，之后复用上一次成功的地址 |
| | `--data-dir` | 数据目录，默认 `./data/master` |
| | `--config` | 用 `service.json` 指定以上设置和日志文件，代替命令行参数 |
| | `--reset-admin-password [--username 名称]` | Master 停止时重置管理员密码 |
| `oss-transfer-agent` | `--join-url` | 邀请链接，只能使用一次，30 分钟内有效。每次传入 `--join-url` 都会执行加入，也可以重新加入已在 Master 上移除的节点。已注册的节点会被拒绝（HTTP 409）。复制时带上的 `?lang=…` 等安装参数会被忽略 |
| | `--master-url` 和 `--join-token` | 代替 `--join-url`：分别给出 Master 地址和邀请令牌（也可用环境变量 `OSS_TRANSFER_JOIN_TOKEN`） |
| | `--data-dir` | 数据目录，默认 `./data/agent`，保存节点身份；之后启动只需要它 |
| | `--label`、`--address` | 节点显示名称；节点地址或名称 |
| | `--enroll-only` | 只完成加入并退出，不开始执行任务 |
| | `--config` | 用 `service.json` 指定数据目录和日志文件 |
| 两者 | `--version` | 显示版本 |

执行节点需要能访问邀请链接中的 Master 地址。`127.0.0.1` 仅适用于同一台机器。需要开机启动时，在运行账户的 crontab 中添加 `@reboot bash /path/install.sh run master start`。执行节点使用 `agent`。

手动运行的服务需要先停止、替换程序后再启动。卸载前用 `bash install.sh run agent uninstall --dry-run` 查看范围。需要保留身份和数据时添加 `--keep-data`。自设的开机启动项需另行移除。详见[卸载](docs/install.zh-CN.md#卸载)。

## 命令行

在安装了 Master 或执行节点的主机上，以 root（或服务所属账号）运行 CLI，会自动连接本机所属的集群，不需要登录：

```sh
oss-transfer-cli task list
oss-transfer-cli task progress <任务ID> --watch 5
oss-transfer-cli task limits <任务ID> --put-qps 200 --bandwidth-mbps 100
oss-transfer-cli node list
```

Docker 部署时，在 Master 容器中运行：`docker compose exec master oss-transfer-cli task list`。管理页面上的所有操作 CLI 均可完成，加 `--json` 输出结构化数据，方便编写脚本。远程登录、创建任务和退出状态码见 [CLI 文档](docs/cli.zh-CN.md)。

## 升级

建议在没有运行中的任务时升级。

1. 在 **运维工具 → 版本更新** 中更新 Master，或运行 `oss-transfer-cli update master --yes`。
2. 在 **执行节点 → 版本更新** 中点击 **更新全部节点**，执行节点逐台更新。Docker 执行节点需要重建容器来更新，点击其 **更新命令** 按钮查看命令（见 [Docker Compose](docs/docker-compose.zh-CN.md#容器中的执行节点)）。版本已与 Master 一致时，按钮显示为 **重建命令**，可用于添加目录挂载等配置。

升级前自动备份，新版本通过健康检查后才删除备份。启动失败时自动回滚。重新运行安装命令也可以升级。检测更新只提供正式版，如需试用 beta 版本，见[试用预发布版本](docs/operations.zh-CN.md#试用预发布版本)。

重装前备份各角色的配置、数据库和对应密钥（`master.db.key` 或 `agent.db.key`）。使用安装脚本卸载时，先预览清理范围。保留配置和数据需指定 `--keep-data`，Windows 使用 `-KeepData`。参见[卸载](docs/install.zh-CN.md#卸载)。

## 注意事项

默认的“跳过同名对象或文件”只比较名称。目标端有同名对象时直接跳过，不比较内容。后续轮次应使用 **覆盖有变化的对象**，并用[对象比对](docs/operations.zh-CN.md#对象比对)验收。

迁移只复制对象，不删除对象。在源端删除的对象仍然保留在目标端，对象比对时列在“目标多余”中。清理方法见[源端删除的对象](docs/planning.zh-CN.md#源端删除的对象)。

本地路径指执行节点主机上的路径。多个节点处理同一目录时，须挂载同一份存储，挂载路径可以不同。预检通过读写测试文件校验共享目录。若所有节点都因权限不足、目录只读或空间不足而无法写入上传源，预检改为抽查最多 16 个文件，核对相对路径、大小和首尾各 64 KiB 的内容摘要。相同的副本也可能通过抽查。新增节点默认重新预检，即使创建任务时已跳过校验。详见[共享目录校验](docs/operations.zh-CN.md#共享目录校验)。

一次扫描无法捕获已经扫描过的对象后续的改写。切换前请停止源端写入，等待事件处理完成，执行一次补漏并核验结果。详见[增量迁移与切换](docs/planning.zh-CN.md#增量迁移与切换)。

## 支持的平台

| 系统 | 架构 |
| --- | --- |
| Linux | amd64、arm64、armv7、riscv64、loong64 |
| macOS | amd64、arm64 |
| Windows | amd64、arm64 |
| FreeBSD | amd64、arm64 |

Linux 需要 Bash 4.2 及以上版本。使用系统服务时需要 systemd 219 及以上版本，在线下载需要 curl 7.29 及以上版本。

正式版发布到 [GitHub Releases](https://github.com/MoonWX/oss-transfer/releases)、Docker Hub 和京东云 OSS。Linux、macOS 和 FreeBSD 使用 `install.sh`，Windows 使用 `Install.ps1`。离线环境请按[离线安装](docs/offline-install.zh-CN.md)准备对应的平台包。

## 文档

| 文档 | 内容 |
| --- | --- |
| [规划迁移](docs/planning.zh-CN.md) | 部署拓扑、端口和防火墙、存储权限、速度与容量、验收、增量迁移与切换 |
| [安全说明](docs/security.zh-CN.md) | 网络暴露面、HTTPS、存储凭证、密码、会话、加入指令和服务运行身份 |
| [安装选项](docs/install.zh-CN.md) | 各系统的安装方法、指定版本或预发布版本、目录、端口、重装和反向代理 |
| [离线安装](docs/offline-install.zh-CN.md) | 在无法联网的环境中安装 |
| [Docker Compose](docs/docker-compose.zh-CN.md) | 在 Linux 和 Docker Desktop 上用容器部署、容器中的执行节点、目录挂载、日志、CLI、更新和删除 |
| [CLI](docs/cli.zh-CN.md) | 命令行的全部用法 |
| [独立事件接收器](eventqueue/receiver/README.zh-CN.md) | 队列组件、接收组、副本和故障边界 |
| [运维说明](docs/operations.zh-CN.md) | 并发、扫描并发、节点限速、任务限速分配、存储限流、大对象、对象比对、升级、预发布版本、故障转移、调整执行节点、断点续扫、重置密码 |
| [数据库维护](docs/database-maintenance.zh-CN.md) | 回收数据库文件空间 |
| [从 V4.0.x 升级](docs/migration.zh-CN.md) | 旧版本数据的离线转换 |
| [关键问题回归测试](docs/development/regression-checklist.zh-CN.md) | 按改动选择用例，复现并行、补传、队列故障和升级问题，生成验收记录 |

## 从源码构建

需要 Go 1.26.11 或更高的 1.26 版本（`go.mod` 要求 1.26.11，用于修复 CVE-2026-27139），Node.js 22.12 或更高版本，以及 Python 3。

```sh
./build.sh          # 构建当前系统和架构
./build.sh --all    # 构建全部平台
./build.sh --test   # 先运行测试再打包
```

安装包和校验文件输出到 `output/packages/`。CI 测试和发布流程见[验收测试](.github/acceptance/README.zh-CN.md)和[发布流程](.github/RELEASING.zh-CN.md)。代码结构如下：

| 目录 | 内容 |
| --- | --- |
| `cmd/` | Master 和 Agent 的入口 |
| `internal/` | 调度、传输引擎、存储适配和 Agent 通信 |
| `cli/` | `oss-transfer-cli` |
| `frontend/` | 管理页面（React + MUI） |
| `deploy/` | 安装脚本、打包和发布 |
