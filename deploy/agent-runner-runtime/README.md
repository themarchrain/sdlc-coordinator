# Agent Runner 投放目录

Codex 官方包放到本目录后，Dockerfile 只 `COPY` 再展开，不在构建时下载 Agent CLI。开发工具链通过 Alpine 软件仓库在构建时安装，需要访问软件源。目录相对仓库根为 `deploy/agent-runner-runtime/`。大包不要提交 Git，只提交本 README、`materialize.sh` 和各子目录的 `.gitkeep`。

## 镜像运行时来源

| 工具 | 来源 | 说明 |
|---|---|---|
| codex | **本目录投放** `codex-package/` | **必投**；musl 静态二进制，alpine 原生兼容 |
| claude | **本目录投放**（可选） | 只投 musl 变体；目录为空或缺席时跳过 |
| pi | **本目录投放** | **必投**；npm 安装树打包；镜像内解到 `/opt/pi`，版本钉 1.11.0 |
| go 1.25 | 镜像内复制自 builder 阶段 | 不投放；`GOPROXY` 默认 `proxy.golang.org` |
| JDK 8 / 17 / 21 | Alpine 3.24 apk | 默认使用 21，通过 JAVA8_HOME、JAVA17_HOME、JAVA21_HOME 选择版本 |
| Node.js 24 / npm / pnpm 11 / Maven 3.9 | Alpine 3.24 apk | 构建时必装，不再从投放目录覆盖 |
| Python / pip / git / bash / su-exec | Alpine 3.24 apk | Python 支持项目虚拟环境 |

Claude 投放子目录形态与 Codex 相同：已解压的树（含 `bin/`）或一个 tar（`.tar` / `.tar.gz` / `.tar.xz`）。旧 node、jdk、maven 投放目录不再读取。

## 可选子目录：`claude/`（musl 变体为唯一投放形态）

claude 二进制**必须投放 musl 变体**（npm 平台包 `@anthropic-ai/claude-code-linux-x64-musl`，当前钉 **2.1.354** 实测版），**禁止**经 npm 默认安装/下载路径拿 glibc 主包形态。

`2.1.354` 的 npm 包解压后可执行文件位于 `package/claude`（不含 `bin/` 层级），投放时需落到 `deploy/agent-runner-runtime/claude/bin/claude`；不要把原始 npm `.tgz` 直接放进 `claude/`。

**获取步骤（部署机）**：

```bash
cd "$(mktemp -d)"
npm pack @anthropic-ai/claude-code-linux-x64-musl@2.1.354   # 注意 -musl 后缀；默认路径给的是 glibc 变体
tar -xzf anthropic-ai-claude-code-linux-x64-musl-2.1.354.tgz
mkdir -p <repo>/deploy/agent-runner-runtime/claude/bin
cp package/claude <repo>/deploy/agent-runner-runtime/claude/bin/claude
chmod 0755 <repo>/deploy/agent-runner-runtime/claude/bin/claude
<repo>/deploy/agent-runner-runtime/claude/bin/claude --version    # 期望输出 2.1.354 (Claude Code)
```

**投放后验证（必做）**：interpreter 检查必须是 musl loader——

```bash
file deploy/agent-runner-runtime/claude/bin/claude
# 正确: interpreter /lib/ld-musl-x86_64.so.1
# 错误: interpreter /lib64/ld-linux-x86-64.so.2  ← glibc 变体，重新按上面步骤获取
```

**构建期校验**：`/opt/claude/bin/claude` 不存在时跳过并打印提示；一旦存在（含符号链接），镜像构建会校验可执行权限并以 `su-exec agent /opt/claude/bin/claude --version` 验证，失败直接中断构建。glibc 变体在 alpine 底座上运行会在符号解析处失败（exit 127），不要投放 glibc 变体。

## 必投子目录：`pi/`（npm 安装树 tar）

pi 以 npm 安装树投放，镜像内解到 `/opt/pi`，入口是 `/opt/pi/node_modules/@earendil-works/pi-coding-agent/dist/bundle/cli.js`。版本钉 **1.11.0**，需要 Node ≥ 22.19（镜像已装 `nodejs~24`，不再单独投放 node）。launcher 允许列表已包含该入口路径。

**获取步骤（部署机，需联网）**：

```bash
npm install --omit=dev --prefix /tmp/pi-vendor @earendil-works/pi-coding-agent@1.11.0
tar -C /tmp/pi-vendor -czf /tmp/pi-1.11.0.tar.gz .
mkdir -p <repo>/deploy/agent-runner-runtime/pi
cp /tmp/pi-1.11.0.tar.gz <repo>/deploy/agent-runner-runtime/pi/
```

打包根必须就是 `npm --prefix` 的安装树（tar 内容以 `./node_modules/...` 开头）；解压后才会是 `/opt/pi/node_modules/...`。安装树约 170MB，tar 后约 27MB。目录为空或缺席时构建直接失败：`materialize.sh` 报缺件，镜像层的 `test -x` 也要求入口文件存在。

**投放后验证（必做）**：

```bash
docker run --rm --entrypoint /opt/pi/node_modules/@earendil-works/pi-coding-agent/dist/bundle/cli.js <镜像> --version
# 期望输出 1.11.0
```

构建期也会以 `agent` 用户跑同一条 `--version` 校验，失败即构建失败。

## 必备子目录：`codex-package/`

二选一：**已经解压好的树**（含 `bin/`、`codex-package.json`、`codex-path/`、`codex-resources/`），或 **一个** tar（`.tar` / `.tar.gz` / `.tar.xz`）。不要只丢单个 `codex` 文件。

版本基线 **0.180.0 及以上**（`rust-v0.180.0`；`codexcli` 已采用 `--no-subagents`、`--web-search disabled` 与 `--effort` 专用参数，要求 Codex `0.180.0+`）。官方发布包为 `codex-package-x86_64-unknown-linux-musl.tar.gz`（GitHub Releases `openai/codex` `rust-v0.180.0`），tar 约 191MB，解压约 493MB；`bin/` 内含 `codex`、`codex-code-mode-host`、`codex-exec-server`。投放后在部署机记录 `codex --version` 实际值；构建期会跑同一校验，失败即构建失败。

## 放置示例（在部署机、仓库根）

```bash
mkdir -p deploy/agent-runner-runtime/codex-package
cp -a /path/to/codex-all/. deploy/agent-runner-runtime/codex-package/
./deploy/agent-runner-runtime/codex-package/bin/codex --version
```

## 构建后的镜像内形态

`runner` 用户（uid 10001）能直接调用：`codex`（`/opt/codex/bin/codex`）、`git`、`go`、`python3`、`pip3`、`bash`。

- `AGENT_RUNNER_CODEX_BINARY=/opt/codex/bin/codex`
- `AGENT_RUNNER_PI_BINARY=/opt/pi/node_modules/@earendil-works/pi-coding-agent/dist/bundle/cli.js`
- `GOPROXY=https://proxy.golang.org,direct`（agent 在容器内跑 `go test` 拉依赖用）
- codex 进程由 runner 注入隔离 `CODEX_HOME` 并带 `--ephemeral --ignore-user-config`，镜像层无用户级配置
