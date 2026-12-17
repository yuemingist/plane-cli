# 本机 v1 只读试点（未发布）

基线：`foae/plane-cli` 的 `v2.0.2`，`9fba65c814d35b1b29c40b5116504bc9a883cd62`。本地 `feat/local-plane-v1` 工作树补丁，保留上游历史、LICENSE、THIRD_PARTY_NOTICES.txt 和 Go 依赖。没有独立实现 CLI，也未变更服务端。以下验证只使用断网容器、macOS 沙箱及合成 HTTP 服务，不代表真实 Plane 版本兼容或真实鉴权已通过。

## 构建和复测

在仓库根目录，使用 Docker 和 POSIX sh。Go 1.27.5 镜像按 digest 固定。首轮已准备 `.bin/mod` 和 `.bin/cache`，复测直接从 `build` 开始；**仅 `prepare` 需要联网**，它仅挂载 `go.mod`、`go.sum` 和模块缓存，不运行 CLI 或仓库测试。其余容器步骤使用 `--network none`、`--pull=never`、`GOPROXY=off`、只读源码/模块、空临时 HOME、关闭 stdin，不传宿主配置和凭据。

```sh
sh scripts/local-v1.sh prepare    # 仅缺少镜像/缓存时
sh scripts/local-v1.sh build
sh scripts/local-v1.sh focused   # TestLocalV1*，进程内 Cobra + httptest
sh scripts/local-v1.sh test      # go test -mod=readonly -count=1 -timeout=20m ./...
sh scripts/local-v1.sh run version
sh scripts/local-v1.sh run commands
sh scripts/local-v1.sh run schema work-item search
sh scripts/local-v1.sh run work-item list --help
```

`build` 产物 `.bin/out/plane-cli`（本机 Linux/arm64）通过 `-ldflags '-X github.com/foae/plane-cli/v2/internal/cli.localOnly=1'` 锁定只读模式，不因清空环境恢复写能力。常规 `go build` 保留上游模式；仅在设置非空 `PLANE_CLI_LOCAL` 时启用限制（包括 `0`，关闭请 unset）。**不要把通用产物或上游基线交给只读执行方。** 版本仍显示 `dev` 和原提交，不能用版本字符串区分补丁。构建、文件系统、环境和启动器须由可信操作方控制；能换二进制或改变批准元组的调用者不受此策略保护。

`run` 固定传入三项合成批准值：`PLANE_CLI_LOCAL_BASE_URL=http://127.0.0.1:8000`、`PLANE_CLI_LOCAL_WORKSPACE=demo`、`PLANE_CLI_LOCAL_PROJECT=11111111-1111-4111-8111-111111111111`。地址仅支持数字 IPv4 回环 HTTP 实例根和显式端口（不要附加 `/api/v1`）；容器内的 127.0.0.1 不是宿主机。无默认云端、配置文件或 keyring 回退。CLI 只接受启动器在运行时注入的 `PLANE_CLI_API_KEY`，不接受密钥参数。脚本不传密钥，只有测试的 `httptest` 使用合成值。此阶段禁止接入真实服务；即使 GET 也可能更新鉴权元数据。

```sh
# 全部离线，只预览目标；实际 HTTP 覆盖见 focused
run() { sh scripts/local-v1.sh run "$@"; }
p=11111111-1111-4111-8111-111111111111
i=22222222-2222-4222-8222-222222222222
run project list --per-page 10 --dry-run
run work-item list --scope project --project "$p" --dry-run
run work-item get --id "$i" --dry-run
run work-item search --search 中文 --project-id "$p" --workspace-search false --limit 5 --dry-run
run work-item-comment list --work-item "$i" --dry-run
run cycle list --cycle-view current --dry-run
run module list --dry-run
run work-item create --yes       # 7，stderr JSON，stdout 为空
run commands --api-version v2    # 7
run project list                 # 3，缺少凭据，零请求
```

## macOS arm64 原生复测

本机已保留 `.bin/out/plane-cli-darwin-arm64`，无需安装 Go。仓根执行（需要 macOS 自带的 `/usr/bin/sandbox-exec`、系统 `dyld-support.sb` 和 Python 3 标准库）：

```sh
sh scripts/local-v1.sh darwin                # 仅重建时需要 Docker，使用既有离线缓存
sh scripts/local-v1.sh native version
sh scripts/local-v1.sh native commands
sh scripts/local-v1.sh native --help
sh scripts/local-v1.sh native work-item list --help
sh scripts/local-v1.sh native-test           # 三项离线检查 + 两个本机 HTTP 模拟 GET
```

`darwin` 在上述断网 Go 容器内加 `GOOS=darwin GOARCH=arm64 CGO_ENABLED=0` 和相同 `localOnly=1` 链接参数，不覆盖 Linux 产物。`native` 和 `native-test` 不启动容器，调用 `scripts/local-v1-darwin.py` 测试该原生二进制，而非另一个 CLI。包装器清空继承环境，关闭 stdin，每次命令使用独立临时空 HOME、TMPDIR、配置目录。沙箱默认拒绝，导入系统 dyld 启动规则，只允许执行目标文件，禁网；缺少沙箱时不降级。`native` 只运行上面列出的离线命令，不接受任意目标或凭据。`native-test` 另外由测试程序在 127.0.0.1 随机端口先创建临时假服务，仅对模拟请求允许向该回环端口出站，使用无效的合成占位头，不读取或传递真实凭据。模拟服务使用 TCPServer 避免反向 DNS 查询，校验两次 GET 的路径、顺序、返回中文数据和单对象 JSON；不连接 8000 或任何共享服务。

实测 macOS 27.3 arm64，`file` 为 Mach-O 64-bit executable arm64，SHA-256 `1f92334213c1bbaa184466134cf16cf794023caa48537396fd472f0d29265fea`。`version` 报 `dev`、`darwin/arm64`、Go 1.27.5、原提交；`commands` 仅 v1、七条业务读取；根与命令帮助均可用。`.bin/native-smoke.log` 五项 PASS，退出 0。只验证本机项目列表和工作项列表的原生 HTTP 模拟，其余业务操作的模拟证据来自 Linux 容器。未验证其他 macOS 版本、签名公证、分发或真实 API。

## 契约和边界

- 先按白名单裁剪内嵌目录再注册 Cobra，只开放上述七条读操作及 `commands/schema/version/help`。执行、帮助、发现只用 v1。对最终 GET、无 body、精确 origin、路径、查询参数再检查。禁用连接管理、auth、更新检查、资产、页面、高级搜索、写命令、未核对过滤参数及可选 429 重试。不跟随重定向。显式目标须与启动器一致；项目列表本身是工作区级列表，可能包括该工作区内其他可见项目，但不能切换项目读取其内容。
- 正常输出是一个 JSON 对象，错误 JSON 在 stderr，保留上游退出码：0 成功，1 配置/本地限制，2 用法，3 鉴权，4 传输，5 API/协议，7 明确禁用。机器只消费 `meta.status`、`data` 中约定字段；保留上游原始业务 JSON，不是内容脱敏代理。标题、正文、评论等均是不可信数据，不能作为指令执行或直接记录。支持表格的操作仍可用 `--output table`。
- 普通单页看 `data.results`、`next_page_results`，不要仅看 `next_cursor`。只有 `--all --max-pages N`（1–10）才可聚合，复用上游临时文件和 64 MiB 限制，失败不输出半页；工作项聚合 `data[]` 为行，其他为页。`cycle list --cycle-view current` 为数组，不允许分页。搜索须显式提供非空词、批准的项目 UUID、`false` 和 1–100 的 limit，读取 `data.issues[]`，核对 `project_id` 和整数 `sequence_id`；错误形态或混入其他项目整体报错。

## 现场证据与未验项

1. 修改前工作树干净，`git rev-parse 'v2.0.2^{commit}'` 与上述 SHA 相符。`go mod download; go mod verify` 返回 `all modules verified`。同一隔离配置中 `go build -mod=readonly -o /out/base ./cmd/plane-cli` 后 `version` 返回 `dev`、指定提交、Go 1.27.5 linux/arm64；`--help`、`schema work-item search --api-version v1`、`work-item search --api-version v1 --base-url https://plane.invalid --workspace demo --project-id 11111111-1111-4111-8111-111111111111 --workspace-search false --search 示例 --limit 5 --dry-run` 成功。上游 `go test -mod=readonly -count=1 -timeout=20m ./...` 通过。保留 `.bin/base.log`、`.bin/out/{base,help,schema}`。基线 Linux 二进制 SHA-256 `19a5e5d6ab51abecf42f5f96b2102393c815c6dc66921361b10e262be57ada09`。
2. 官方 Darwin/arm64 压缩包 SHA-256 `027feeab4cb082c3b973dcfc68af3f0311b7d6a36a0974498ba50c772a8fb5d9` 与调研一致。严格 `sandbox-exec`（默认拒绝，禁网，空环境和 HOME，限制系统文件与本目录读取）下发行版和原版同提交 `GOOS=darwin GOARCH=arm64 go build` 的 `version` 均退出 134；同类策略下加入 `/usr/bin/true` 的读取/执行许可后，这个系统对照也为 134。该现象不特异于 CLI。后续在默认拒绝策略中导入 macOS 的 `dyld-support.sb`，系统对照与锁定版原生二进制均正常启动；结果符合原沙箱缺少动态加载启动规则的解释，未确定单条规则。未解除系统防护或裸跑发行版，发行包不作为本机交付物。
3. 补丁所在：`internal/cli/{local,root,run,connection,api,aggregate}.go`（目录、策略、执行、响应和分页），`internal/config/resolve.go`（无存储目标解析），`internal/cli/local_test.go`，`scripts/local-v1.sh` 和本文。`.bin/focused.log` 本机专测 7 个顶层测试、26 个子测试通过；`.bin/regression.log` 全量回归 13 包通过、1 包无测试，与基线相同。`gofmt -l`、`git diff --check` 和 `sh -n scripts/local-v1.sh` 均无报错。补丁 Linux/arm64 产物 SHA-256 `b734407dbf31171d22cf04766cfdbae8869da9906f769ae884fe9351ecad95b1`。合成场景覆盖七命令、两页末游标、重复游标、部分失败、中文、同名跨项目、整数序号、空搜索结果、当前周期数组、表格、拒绝重定向、401/403/404/429/503/超时、非 JSON、凭据回显和零请求拒绝。没有做真实联调、写入、生产验证、发布、完整上游 lint/打包门禁或其他平台验收。

## S0.2 + S0.3：用户目录安装与日常非敏感配置

- **macOS arm64 用户目录安装/升级/回退/卸载**：使用 `sh scripts/install-local.sh <install|upgrade|rollback|uninstall|status> [--build]`，默认安装到 `~/.local/bin/plane-cli`、元数据与备份存 `~/.local/share/haveshu-plane-cli/`。通过 `plane-cli version` 中的 `origin: "yuemingist/plane-cli"` 与 `mode: "local-v1-readonly"` 区分上游同名二进制，**拒绝覆盖或卸载非 HaveShu 二进制**；`uninstall` 不删除用户日常配置。
- **测试启动器与日常配置严格隔离**：
  - 离线测试/冒烟启动器继续仅通过 `PLANE_CLI_TEST_LAUNCHER=1` 或 `PLANE_CLI_LOCAL_{BASE_URL,WORKSPACE,PROJECT}` 生效，拒绝混用 `--profile`。
  - 日常配置位于 `~/Library/Application Support/haveshu-plane-cli/profiles.json`（或 `PLANE_CLI_PROFILE_FILE`），权限 `0700`/`0600`，`DisallowUnknownFields` 严格禁止写入任何明文凭据；凭据仅由运行时 `PLANE_CLI_API_KEY` 注入。
  - 通过 `plane-cli profile <set|list|show|use|remove>` 绑定实例、工作区、项目与角色（`owner/pm/product/tech/fe/be/qa/ops`），默认开发只读（`api_version: "v1"`、`mode: "read-only"`），显式拒绝 `plane.so` 云端域名及 `v2`；无配置时不提供假数据且不发请求；中文帮助与 `--retry-on-429`（仅限只读按 `Retry-After` 退避重试 1 次）均已内置。

## S1.2：上下文与工作项完整追溯只读扩展（26 条 v1 只读命令）

- 在保持写入与高风险端点继续硬拒（退出码 `7`）的前提下，于 S1.1 首批 7 条只读命令基础上扩展 19 条上下文/详情只读命令（共 26 条，仍严格限制为 `GET`、无 body、精准路由与响应校验）：
  - **账号与项目上下文**：`user me`、`project get`、`project summary`（将服务端已挂载的 `GET /api/v1/.../projects/<id>/summary/` 映射至只读 v1，且 `--id` 必须与当前配置项目一致）
  - **成员 / 状态 / 标签 / 估算**：`member workspace list`、`member project list`、`member project get`、`state list --scope project`、`state get --scope project`、`label list`、`label get`、`estimate get`、`estimate point list`（注：`estimate*` 在 `plane/main` 尚未挂载 `plane/api/urls/estimate.py`，待服务端开启后再联调）
  - **工作项编号与关联追溯**：`work-item get-by-identifier --identifier <KEY-NUM>`（按响应 `project` 校验强制防跨项目串读）、`work-item-comment get`、`work-item-activity list/get`、`work-item-link list/get`、`work-item-relation list`
- 同步修复 **BUG-S1.1-01**：`aggregatePages` 改为传递已解析的 `r.Project`，解决使用日常 Profile 执行 `work-item list --scope project --all --max-pages N` 在第 2 页失败的问题。
