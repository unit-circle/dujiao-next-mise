# Dujiao-Next Mise

基于 [Dujiao-Next](https://github.com/dujiao-next/dujiao-next) `v1.6.1` 的数字商品商城，包含完整 Go 后端、Vue 用户前台和管理后台。当前版本为 `v1.6.1+mise.14`，提供 Mise 供应商接入、直接交付、动态升级报价、Codex 自定义额度、接码业务、团队账户和订单售后。

**这是可自行部署的程序。** 仓库和安装包不包含店铺数据库、订单、客户资料、供应商密钥、支付配置、SMTP 账号或后台密码。安装后请使用自己的资料完成配置。

- [下载本分支 Release](https://github.com/unit-circle/dujiao-next-mise/releases)
- [Mise 配置、定价规则和升级说明](MISE-INTEGRATION.md)
- [配置示例](config.yml.example) · [GPL-3.0 许可证](LICENSE)

## 已包含的功能

- 同一商品选择兑换码或直接交付，规格与交付方式保留在 URL，购买进入独立结算页。
- 直接交付先核查账号并取得供应商报价，再用本站钱包或已配置渠道收款；刷新恢复原订单。
- ChatGPT 升级包含 Plus、Pro 100、Pro 200、Pro 500；Codex 支持固定档位及 250–250,000、步长 250 的直接交付额度。
- 账号资料提交后清空，不写入浏览器存储；目标邮箱仅在当前页面内存展示，并标注来自本次输入。供应商核查结果单独展示。
- 账户概览、Passkey、TOTP、活跃设备列表及单设备/全部设备退出；团队共享主账户钱包，由主账户分配购买权限和累计消费上限。
- 邮箱验证后认领游客订单与可核实款项、低余额邮件提醒、已结算佣金转入钱包，以及可配置的余额提现申请和人工审核流程。
- 独立接码商品支持付款后次数直接到账或卡密交付；用户在 `/sms` 兑换、获取号码、查看验证码与历史记录，后台管理可售容量和本店卡密。
- 折叠订单卡片、商品交付详情弹窗、隐藏/查看/复制卡密、退款资格与截止时间、申请及处理进度；后台支持上游退款跟踪和人工现金退回登记。
- 商品页显示已配置的规格批发阶梯，购物车按数量匹配价格；正确区分上游无限库存、有限库存与售罄。
- 验证码和订单通知采用统一的店铺品牌邮件样式，支持同源店铺 Logo、商品明细、订单按钮及纯文本内容。
- `classic`、`vault`、`atelier` 三套前台模板，简体中文、繁体中文与英语。

供应商支持范围以自己账号可见的目录、报价和项目为准。接码服务默认关闭，需要自己的供应商 API 凭据与额度；它与本站手机号验证是两项功能，后者目前仅预留配置入口，尚未接通短信发送服务。安装程序不会自动创建商品、接通支付、发送邮件或生成教程文章，配置步骤见 [MISE-INTEGRATION.md](MISE-INTEGRATION.md)。

## 新服务器安装

支持 Ubuntu 22.04+ / Debian 12+。准备已解析到该服务器的域名，开放 SSH 和网站所需的 80/443 端口，使用 root 或可执行 sudo 的账号。应用端口默认 `8080`，只监听 `127.0.0.1`，不需要向公网开放。

安装器会交互配置 systemd、Redis、Nginx、HTTPS、管理员账号、后台路径和应用端口。它用于新安装，不会自动接管现有手动部署。安装本身会安装依赖并写入服务器配置。

### 在 Windows 上发起安装

Windows 需要 PowerShell 5.1+ 和 OpenSSH 客户端。在源码目录执行，替换示例主机和 SSH 端口：

```powershell
.\scripts\deploy-remote.ps1 -HostName 'vps.example.com' -User 'root' -SshPort 22
```

若 PowerShell 的默认策略阻止运行脚本，先审阅脚本，再用下面的单进程命令；它不会修改全局执行策略。连接后台脚本也可使用同样的 `-File` 调用方式，并附上它需要的参数：

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\scripts\deploy-remote.ps1 -HostName 'vps.example.com' -User 'root' -SshPort 22
```

脚本默认部署 `v1.6.1+mise.14`，从本仓库该版本的 Release 下载安装器及校验清单，校验通过后在 VPS 上运行交互安装。服务器需先有 `bash`、`curl` 和 GNU coreutils；缺少时会提示。SSH 密码由 OpenSSH 在终端读取，脚本不保存密码、不复制私钥。

先查看计划而不连接网络：

```powershell
.\scripts\deploy-remote.ps1 -HostName 'vps.example.com' -User 'root' -SshPort 22 -DryRun
```

使用 `-ReleaseVersion` 指定其他已发布版本；非默认私钥可用 `-IdentityFile 'C:\Keys\shop_ed25519'`。首次连接要核对服务器 SSH 主机指纹。脚本不使用用户 SSH 配置中的额外转发或跳板参数。

### 在 Linux 服务器上安装

以下示例固定版本并先校验安装器。不要继续执行下载或校验失败的文件：

```bash
set -eu
release_tag='v1.6.1+mise.14'
release_version='1.6.1+mise.14'
release_url="https://github.com/unit-circle/dujiao-next-mise/releases/download/$release_tag"
install_dir="$(mktemp -d)"
cd "$install_dir"
curl -fL --proto '=https' "$release_url/dujiao-next-manager.sh" -o dujiao-next-manager.sh
curl -fL --proto '=https' "$release_url/dujiao-next_${release_version}_checksums.txt" -o checksums.txt
awk '$2 == "dujiao-next-manager.sh" {print; n++} END {if (n != 1) exit 1}' checksums.txt > manager.sha256
sha256sum --check --strict manager.sha256
sudo bash ./dujiao-next-manager.sh install --release-tag "$release_tag"
```

安装后用 `sudo dujiao-next-manager status`、`sudo dujiao-next-manager logs app` 或 `sudo dujiao-next-manager` 管理菜单。程序为 `/opt/dujiao-next/dujiao-next`，运行配置和数据位置以安装器输出为准。

域名与 HTTPS 完成后，安装器按该域名配置 Passkey 的 RP ID、固定 HTTPS origin 和 CORS。公网反向代理不开放管理页面及管理 API，后台通过 SSH 隧道访问。

## 换一台 Windows 电脑访问后台

将 `scripts/connect-admin.ps1` 复制到另一台有 OpenSSH 的电脑。填入自己的服务器、应用端口和**实际后台路径**，示例路径不是服务器已有设置：

```powershell
.\scripts\connect-admin.ps1 -HostName 'vps.example.com' -User 'root' -SshPort 22 `
  -AdminPath '/your-admin-path' -LocalPort 18080 -AppPort 8080
```

认证成功后保持终端打开，在浏览器访问 `http://127.0.0.1:18080/your-admin-path/`，再输入自己的商城管理员账号。SSH 登录与商城后台登录是两套不同凭据。按 `Ctrl+C` 关闭本次隧道；本地端口被占用时换一个 `-LocalPort`。

`-DryRun` 只显示参数；`-IdentityFile` 指定自己的私钥文件路径，脚本不读取或保存私钥内容。隧道仅绑定本机回环地址，其他设备不能通过本机局域网地址访问它。

### 隧道正常但后台白屏时

如果后台 HTML 引用的 `/assets/*.js` 返回了前台 HTML，而后台路径下的同名脚本正常，可在 Windows 上增加本地入口。它通过现有的 `127.0.0.1:18080` 隧道加载同一份后台，补全页面基址并转发静态资源。无需开放公网后台。

在仓库根目录运行以下命令，将示例路径替换为实际后台路径。注册脚本会立即启动程序，并在当前用户登录 Windows 时自动运行。

```powershell
$exe = Join-Path $HOME 'mise-admin-local.exe'
go build -trimpath -ldflags '-H=windowsgui' -o $exe ./cmd/admin-local
.\scripts\register-local-admin.ps1 -Executable $exe -AdminPath '/your-admin-path'
```

在浏览器打开 `http://127.0.0.1:18081/`，首次使用新端口需重新登录。原隧道仍需运行，若它也已配置为登录自启，今后只需打开浏览器。可在任务计划程序中停止并禁用 `Mise-LocalAdmin-18081`，原隧道不受影响。

隧道带宽低时，注册时可附加 `-StaticDir 'D:\path\to\admin\dist'`，指向可信的同版后台构建目录。只有带内容哈希的 JS 和 CSS 文件会从本地读取，缺失文件、入口 HTML 和 API 仍通过原隧道获取。

## 安装后的配置顺序

1. 在后台填写店名、币种、联系方式、页脚和公告，替换示例内容。
2. 配置自己的支付渠道和回调地址；钱包、手续费、退款仍按本站配置处理。
3. 配置自己的 SMTP、站点 HTTPS 地址和店铺 Logo，验证邮件送达，再开启需要邮件验证码的功能。
4. 添加自己的 `misebako` 连接，导入商品，核对规格映射、成本和售价。
5. 按 [接入文档](MISE-INTEGRATION.md#商品与规格配置) 配置升级商品、Codex 基础规格和直接交付教程。
6. 如需接码业务，在“对接管理 → 接码业务”配置自己的接口、成本与套餐；接码次数、交付方式由专用商品设置管理，详见 [接码业务](MISE-INTEGRATION.md#接码业务)。
7. 核对 [钱包提现与订单售后规则](MISE-INTEGRATION.md#钱包提现与订单售后)，设置自己的收款方式与客服联系方式，再决定是否开放提现。
8. 先在隔离环境验证核查、报价、支付回调、交付和退款。真实采购或取号可能消耗自己的额度，模拟回归不等于真实交付成功。

## 从源码构建

工具版本：Go `1.26.5`、Node.js `24`、pnpm `10.34.3`。使用仓库的 `go.sum` 和两个前端锁文件。Linux 全量测试还需要 C 编译器；正式二进制使用 `CGO_ENABLED=0`。

```bash
bash scripts/mise-build.sh
```

```powershell
.\scripts\mise-build.ps1
```

构建脚本检查 Go 和两个前端，并构建包含前后台资源的完整程序。依赖下载、测试与构建需要网络及相应时间。构建参数和产物以脚本帮助及输出为准；跳过测试的构建不能作为发布验收。

Release 包含 Linux 程序、完整源码和许可证、安装器及同版本校验清单，例如：

- `dujiao-next_v1.6.1+mise.14_Linux_x86_64.tar.gz`
- `dujiao-next_v1.6.1+mise.14_source.tar.gz`
- `dujiao-next-manager.sh`
- `dujiao-next_1.6.1+mise.14_checksums.txt`

本分支使用 `BuildType=source`，保留禁止用官方二进制覆盖此分支的一键更新保护。以后升级应使用本分支经过验证的完整构建，先备份并在副本中验证数据库迁移。

从 `mise.5` 升级会增加团队、会话、钱包资金核对、接码和售后相关表及索引；程序不通过初始化脚本重置现有商品售价、库存或批发配置。保留原应用加密密钥，升级后检查数据与后台新权限，并在浏览器按 `Ctrl+F5` 加载新界面。正式接收新订单后，回退程序不能直接还原旧数据库；完整检查清单见 [备份与以后升级](MISE-INTEGRATION.md#备份与以后升级)。

## 本地验证

Windows 管理脚本提供无网络预演测试，不需要服务器或凭据：

```powershell
.\scripts\tests\mise-admin-tools.ps1
```

常规测试由构建脚本运行。浏览器回归另外需要开发机上的 Chrome/Chromium、`playwright-core` 和 Python；这些不是部署后店铺的运行依赖。真实 Passkey 回归还需要 [requirements-browser.txt](scripts/tests/requirements-browser.txt) 固定的 `bcrypt` 开发依赖，可在自己的 Python 虚拟环境中安装。下面命令使用自己已经安装的工具和**本机平台可运行的 fullstack 程序**，不会连接真实店铺或供应商：

```powershell
python scripts/tests/mise-passkey-fixture.py `
  --binary 'C:\Builds\dujiao-next.exe' `
  --browser 'C:\Program Files\Google\Chrome\Application\chrome.exe' `
  --playwright 'C:\DevTools\node_modules\playwright-core'
```

该测试独占本地 `15175`，使用全新临时 SQLite 和合成用户，关闭邮件、队列与 Redis，并在结束后停止自己的程序。结果保存在新建的临时目录，可用 `--output` 指定父目录；目录中的测试数据库和运行日志不要加入源码。Linux 可以使用同一个 Python 入口，替换为本机的程序、浏览器和模块路径。

## 开发与架构

| 目录 | 作用 |
| --- | --- |
| `cmd/server/` | 服务入口及管理员操作命令 |
| `internal/modules/` | domain、application、infrastructure、transport、contract 业务分层 |
| `internal/bootstrap/`、`internal/workflows/` | 模块装配与跨模块用例 |
| `internal/upstream/`、`internal/shared/misequote/` | 上游协议及非敏感报价、金额约定 |
| `internal/platform/`、`internal/authz/` | 数据库/HTTP 基础设施与 Casbin 权限 |
| `internal/web/` | 前后台资源嵌入 |
| `frontend/user/`、`frontend/admin/` | Vue 3 前台和后台，开发端口分别为 5173、5174 |
| `internal/architecture/` | 分层和依赖约束测试 |

后端是模块化单体，使用 Gin、GORM、SQLite/PostgreSQL，Redis/asynq 处理后台任务。模块通过 `contract/` 协作，只有相应 `infrastructure/gormstore` 层直接使用 GORM；规则由架构测试约束。

不带标签时仅启动 API；`fullstack` 将两个前端嵌入二进制，`release` 启用正式外链行为。后台须以 `build:fullstack` 或相应 `VITE_FULLSTACK` 设置构建，运行时才按 `web.admin_path` 替换入口，不能把路径写死进前端。

```bash
go run ./cmd/server -mode api
# 在另外两个终端分别进入 frontend/user 和 frontend/admin：
pnpm install --frozen-lockfile
pnpm run dev
```

开发前复制并填写 `config.yml.example`，分别生成不同的应用加密、管理员 JWT 和用户 JWT 密钥，不要提交运行配置。完整程序支持 `-mode api`、`-mode worker` 和默认 `all` 模式；健康检查是 `GET /health`。

修改业务代码后运行 `go vet ./...`、`go test ./...` 和两个前端的 `pnpm run test`、构建；嵌入资源还需验证 `release,fullstack` 构建。SQLite 事务内只使用当前事务句柄，配置提前读取，网络请求放在事务之外。新增管理 API 同步 Casbin 内置角色，用户文案覆盖三种语言。更多约束见 [AGENTS.md](AGENTS.md)。

## 上游与许可

本项目基于 Dujiao-Next `v1.6.1`，基础提交 `f7b4354f121bae4f265724c687042ebea1a5934a`，按 [GNU GPL v3](LICENSE) 发布。原项目及依赖版权和许可保留；本仓库是独立分支，不代表原项目、Mise 或供应商官方背书。

接口与流程参考：[Mise packages](https://github.com/misebako/packages)、[Noren](https://github.com/misebako/noren)、[GetCodex Plus store](https://github.com/getcodex-plus/store)。供应商商城的品牌、商品内容和商家账户不随本仓库授予使用权，请配置自己的店铺内容。
