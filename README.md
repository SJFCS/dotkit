# dotkit

dotkit 是一个声明式 dotfile、软件包和 Hook 管理工具。实现位于 `dotkit-src`，本目录保存实际环境声明。

```text
.
├── .configs/                  # 仓库内的 dotfile 源
├── .dotkit/
│   ├── applications/          # 应用声明
│   ├── hosts/                 # 主机选择与条件
│   ├── hooks/                 # Hook 和加密脚本
│   ├── config.yaml            # 项目配置
│   └── .state/                # 锁、所有权、备份、摘要、检查点
└── dotkit-src/                # Go 实现
```

`sync` 暂不实现。`apply` 不会自动执行包管理器的 `update` 或 `upgrade`。

## 快速开始

```bash
cd dotkit-src
go build -o dotkit ./cmd/dotkit
./dotkit init
./dotkit apply -f ~/.dotfile/.dotkit/hosts/macbook.yaml --dry-run
./dotkit apply -f ~/.dotfile/.dotkit/hosts/macbook.yaml
```

全局配置位于 `~/.config/dotkit/config`（macOS/Linux，支持 `XDG_CONFIG_HOME`），保存默认 `workdir` 和本机 host 名称：

```yaml
workdir: /Users/alice/.dotfile
host: alice-macbook
```

`host` 是本机在 `.dotkit/hosts` 中使用的主机声明名称。`init` 会同时记录它；旧配置缺少 `host` 时会在仓库中按当前机器事实匹配唯一的 host 并自动补写，存在多个匹配项时要求重新运行 `init`。未配置时工作目录默认使用 `~/.dotfile`。管理命令只读取这个工作目录，不再根据终端当前目录向上寻找仓库；显式传入 `--root PATH` 可覆盖本次命令使用的仓库。

`init` 支持两种模式：

- `local`：在本地创建仓库，写入默认 `config.yaml`、主机声明、可执行的 `.dotkit/hooks/encryption/age.sh`、`.dotkit/hooks/encryption/bw-keychain.sh` 和 `.gitignore`；
- `git`：拉取 Git 仓库并校验 `.dotkit/config.yaml`。

直接运行 `dotkit init` 会进入 Bubble Tea 初始化向导：用 `↑/↓` 或 `Tab` 移动焦点，`空格` 选择本地/Git 模式或切换是否写入本机配置，`回车` 进入下一步；选择 Git 后继续输入仓库地址。非交互执行时可以显式指定：

```bash
dotkit init --print-config
dotkit init --mode local
dotkit init --mode git --url https://github.com/example/dotfiles.git
dotkit init --mode git --branch main --url https://github.com/example/dotfiles.git
```

`dotkit init --print-config` 只把初始化使用的默认 YAML 输出到标准输出，不创建目录、不写入全局 `workdir`，也不启动交互流程。

本地或 Git 初始化成功后都会写入全局 `workdir`。拉取或校验失败时不写入或修改全局 `workdir`。

目标目录已存在时：

- 普通目录直接报错；
- 非 dotkit 的 Git 仓库先询问是否继续初始化；
- 已有 dotkit 仓库始终写入全局 `workdir`，再询问是否为当前机器写入主机声明。

## 命令

命令行由 Cobra 管理，帮助按初始化、配置、加解密、应用与撤销分组显示；参数校验和 Bash、Zsh、Fish、PowerShell 补全均由框架生成。需要人工确认、选择或填写的操作使用 Huh/Bubble Tea 交互组件。

| 命令                                                                                              | 行为                                       |
| ------------------------------------------------------------------------------------------------- | ------------------------------------------ |
| `dotkit init [--dir PATH] [--mode local\|git] [--url URL] [--branch BRANCH]`                      | 选择 local 或 git 模式初始化仓库           |
| `dotkit apply [-f HOST.yaml] [--skip-packages\|--skip-config] [--dry-run] [--yes]` | 解析、展示并确认执行计划 |
| `dotkit unapply [-f HOST.yaml] [--skip-packages\|--skip-config] [--force] [--dry-run] [--yes]` | 撤销 apply：恢复 dotfile，并默认卸载所选应用声明的软件包 |
| `dotkit add SOURCE [--name NAME] [--permissions 0755] [--replace]` | 登记 dotfile；`--replace` 仅部署该 dotfile |
| `dotkit edit PATH`                                                               | 编辑已登记的源文件                         |
| `dotkit list-file [-f HOST.yaml ...]`                                             | 列出所选主机管理的目标文件                 |
| `dotkit vim-wrapper [-f HOST.yaml ...] [--all]`                                   | 交互选择 hosts 文件并输出 Vim 包装函数     |
| `dotkit encrypt [PATH...]`                                                       | 原地加密明文文件并自动更新加密规则         |
| `dotkit decrypt [PATH...]`                                                       | 原地解密已配置的加密文件                   |
| `dotkit completion bash\|zsh\|fish\|powershell`                                   | 输出 Shell 补全脚本                        |

`apply`、`unapply`、`list-file` 和 `vim-wrapper` 未传 `-f` 时，根据当前 `user`、`os`、`distro`、`hostname`、`arch` 匹配 `hosts` 配置。显式传入 `-f` 时不重新判断主机条件。

`apply` 和 `unapply` 默认展示声明状态并要求确认；`--dry-run` 完成检测后退出，不创建状态目录或修改文件。执行失败默认立即停止，不承诺回滚已完成的包安装或 Hook；修复问题后重跑会根据当前状态重新生成计划。

在终端中使用 `apply` 或 `unapply` 时，Bubble Tea 面板会立即按应用分组显示声明并默认折叠，同时在后台检测状态。软件包使用 `commands.installed` 的退出码判断是否已安装，配置复用部署规则判断是否已同步；已安装的软件包和已同步的配置仍保留在总览中，但不会重复执行：

- 应用摘要同时显示 `软件包 已安装数/总数` 和 `配置 已同步数/总数`；对应类别仍在检测时显示 `…/总数`；
- 展开后按实际执行顺序列出当前应用的全部条目：`apply` 为 `pre_install` Hook、软件包、配置、`post_install` Hook；`unapply` 为 `pre_uninstall` Hook、配置恢复、软件包卸载、`post_uninstall` Hook。`unapply` 即使没有可执行操作也保留声明，无需恢复的配置显示“已恢复”，无需卸载的软件包显示“已卸载”，仍由其他主机或应用引用时显示“已保留”；
- 软件包行按 `包名`、`管理器`、`状态` 排列，配置行按 `目标路径`、`file`/`template`/`encrypt`、`状态` 排列，Hook 行按 `阶段`、`Hook`、`状态` 排列，类型与状态列在所有条目间共享固定宽度并对齐，状态始终在最后一列；加密模板在类型列显示 `encrypt`，详情中仍分别显示 `Template` 与 `Encrypted`；底部详情会显示 Hook 的实际命令；
- 目标路径在主列表中使用 `~/` 缩写；选中后在底部详情中显示模板、加密、权限、排除项和备注，并把源文件绝对路径与目标路径放在最后，内容超出面板时显示随滚动位置移动的滚动条；
- 加密适用于普通文件和模板，类型列显示 `encrypt`；目录规则内任一文件加密时，该规则行同样显示 `encrypt`；
- 绿色表示 `已安装`、`已同步` 或 `已执行`，黄色表示 `未安装`、`待同步` 或 `待执行`，蓝色动态指示 `检测中`、`安装中`、`部署中` 或 `执行中`，红色表示对应失败状态，灰色表示 `状态未知`。
- Hook 执行结束后会把阶段、命令、执行时间及成功或失败信息写入状态文件；再次打开面板时，最近执行成功的 Hook 显示“已执行”，失败的 Hook 保留待执行状态并在详情中显示上次错误；

交互按键：

- `Tab` 在列表和 Details 之间切换激活分区，标题前的 `●` 表示当前激活分区；
- 列表激活时，`↑/↓` 或 `j/k` 选择分组或条目，`PgUp/PgDn` 翻页，`空格` 展开或折叠当前选中项所属的应用；
- Details 或日志激活时，`↑/↓` 或 `j/k` 逐行滚动，`PgUp/PgDn` 或 `空格` 翻页，鼠标滚轮也滚动当前激活分区；
- 鼠标左键点击 Apps 或 Details 区域会直接激活该分区；
- 详情或日志区域支持双击单词或拖选文本，选中内容会高亮并自动通过 OSC 52 写入终端剪贴板，无需切换鼠标模式；`v` 仍作为释放终端原生鼠标捕获的备用键保留；
- 列表激活时，`→` 或 `l` 展开当前应用，`←` 或 `h` 收起当前应用并定位到分组行；
- 检测期间可以展开和选择，但 `Enter` 执行保持禁用；
- 检测完成后按 `Enter` 执行，`Esc` 或 `q` 取消；`--yes` 会在检测完成后自动执行，`--dry-run` 在检测完成后退出；
- 执行中的条目会自动展开并定位，底部切换为该条目的日志；审查阶段底部显示选中项详情；
- `Ctrl+C` 在检测阶段取消检测，在执行阶段取消当前子进程及后续操作，并等待清理完成后退出面板。

输出不是终端或 `TERM=dumb` 时自动退回纯文本计划和日志，不输出全屏控制序列。交互式 Hook 会暂时交还终端给子进程，结束后恢复状态面板。

`--skip-packages` 跳过包检查、安装和卸载；`apply` 使用它时只处理配置，`unapply` 使用它时只恢复配置并保留软件包。`--skip-config` 跳过配置部署与恢复，只处理软件包。两项不能同时使用；`pre_install`/`post_install` 或 `pre_uninstall`/`post_uninstall` 仍会包裹对应命令剩下的实际阶段。

执行软件包、Hook 或加密步骤期间按 `Ctrl+C` 会取消当前子进程、停止后续操作并正常释放锁；已完成的步骤会保留，重新运行会重新检查现状并继续未完成部分。

重复 `apply` 时，已与期望状态一致的配置部署不会进入计划，也不会重复写入文件或备份。普通文件比较内容与权限；`.tmpl` 文件先渲染，再比较渲染结果与权限；加密普通文件还会比较密文摘要与明文目标，加密模板则解密临时副本后比较渲染结果。

## 应用声明

```yaml
- name: vscode
  metadata:
    category: ide
    groups: [development]
    tags: [development, editor]
    description: Visual Studio Code
  depends:
    - git
    - jetbrains-mono
  packages:
    - pacman: visual-studio-code-bin
    - brew: visual-studio-code
      args: [--cask]
  config:
    - source: .configs/vscode
      permissions: "0755"
      exclude:
        - User/settings.json
      targets:
        windows: "${LOCALAPPDATA}/Programs/Microsoft VS Code/User"
        darwin: ~/Library/Application Support/Code/User
        linux: ~/.config/Code/User
    - source: .configs/vscode/User/settings.json
      encrypt: true
      targets:
        windows: "${LOCALAPPDATA}/Programs/Microsoft VS Code/User/settings.json"
        darwin: ~/Library/Application Support/Code/User/settings.json
        linux: ~/.config/Code/User/settings.json
```

`users` 或 `applications` 中的多份应用声明按 YAML 顺序加载，名称必须唯一。空 YAML 文件会被忽略。

### 选择器与依赖

选择器可以匹配任意顶层或嵌套元数据键，例如 `groups`、`tags`、`category`：

```yaml
- name: macbook
  when:
    user: [admin]
    os: [darwin]
    distro: [macos]
    hostname: [macbook-*, !macbook-old-* ]
    arch: [arm64, !amd64 ]
  applications:
    selector:
      groups: [common, fonts]
      tags: [development]
    include: [vscode]
    exclude: [docker]
```

- `when` 中所有字段都必须满足；同一字段内正向模式为“或”，`!` 模式全部不能命中。
- 选择器各键命中的应用取并集，再与 `include` 合并，最后减去 `exclude`。
- `depends` 只引用应用。依赖会自动补入，并按传递闭包展开。
- 依赖被 `exclude` 显式排除、依赖不存在或 `include` 中的应用不存在时，解析直接报错。
- 未加引号的 `!pattern` 受支持，以兼容上面的原始 YAML 写法。

## 配置部署

每条 `config` 规则都显式包含 `source`、`targets` 和可选的 `encrypt`、`exclude`、`permissions`：

| 字段          | 说明                                                                           |
| ------------- | ------------------------------------------------------------------------------ |
| `source`      | 仓库内文件或目录，相对于仓库根目录；不要求位于 `.configs/<应用名>`             |
| `targets`     | 平台到目标路径的映射；支持 `~` 和 `${ENV}`，相对路径相对于仓库根目录           |
| `encrypt`     | 该源按密文处理；普通文件与模板均可加密                                         |
| `exclude`     | 目录源内不部署的相对路径列表，可用于把加密文件拆到单独规则                      |
| `permissions` | 八进制权限，如 `"0644"`、`"0755"`                                              |

所有配置都物化为普通文件，不再支持软链接部署。`permissions` 表示目标文件权限，与模板渲染无关。

### 权限与可执行位

- 未声明 `permissions` 时，保留源文件权限；目录逐文件部署时也保留每个文件和目录的权限。
- 声明 `permissions` 时，会强制设置所有部署文件的权限，目录本身仍保留源目录权限。
- `add` 为普通文件登记时会记录当前权限；也可用 `--permissions 0755` 显式指定。
- 加密和加解密临时文件都会恢复源文件的权限和可执行位。
- Git 只跟踪可执行位，不保存完整 POSIX 权限；目标上的完整权限由 `permissions` 或当前源文件模式决定。

### 目录源

目录源按文件逐项处理；空目录也会保留。`exclude` 中的文件或目录会跳过且不部署，路径相对于该规则的 `source`。普通文件保持原名，名称以 `.tmpl` 结尾的文件会渲染并移除后缀后部署，例如 `config.tmpl` 生成目标 `config`。如果同一目录内的不同源会映射到同一目标，部署计划直接报错。

单文件规则始终部署到 `targets` 中明确写出的路径，不会修改目标名。若需要把特定文件映射到别的目标或单独加密，请先在目录规则中 `exclude` 它，再为其编写独立规则。

### 原子替换

普通文件和模板都先在同目录创建临时文件，写入并同步后再替换目标。目标原本是软链接时会备份链接本身并替换为普通文件，不会跟随链接修改它指向的文件。被替换的旧内容保存在 `.dotkit/.state/backups/`，执行时会输出备份路径，状态记录保存内容摘要和最近一次可用于恢复的备份。

## 模板

文件名以 `.tmpl` 结尾时使用 Go `text/template` 渲染；其他文件按原始字节复制，其中的 `{{ ... }}` 保持原样。模板只能读取以下数据：

```go
{{ .Host.os }}                 // 主机事实：user、os、distro、hostname、arch
{{ .Metadata.category }}       // 当前应用的 metadata
{{ .AppName }}                 // 当前应用名
{{ env "EXPLICIT_VAR" }}       // 显式读取指定环境变量
{{ expandHome "~/.config" }}   // 展开 ~
{{ default "fallback" .Metadata.value }}
```

模板不会自动注入整个进程环境；环境变量必须通过 `env` 函数显式读取。访问不存在的 map 键会报错，避免生成不完整配置。

## 软件包

`packages` 保留管理器列表格式，`args` 与所属管理器同级：

```yaml
packages:
  - pacman: visual-studio-code-bin
  - brew: visual-studio-code
    args: [--cask]
```

`package_managers.strategy` 当前只支持 `priority`。平台列表顺序即优先级。对每个应用，dotkit 选择平台列表中最先定义且可执行文件可用的管理器，只执行该管理器下的声明；其他管理器的条目是安装备选。

管理器命令是完整 argv，不经过 Shell：

```yaml
package_managers:
  strategy: priority
  platforms:
    darwin: [brew, npm]
    linux: [pacman, brew, npm]
    windows: [winget, scoop, npm]
  managers:
    brew:
      executable: brew
      commands:
        installed:
          - "$executable"
          - list
          - --versions
          - "$package"
        install:
          - install
          - "$package"
          - "$args"
        uninstall:
          - uninstall
          - "$package"
```

占位符规则：

- `$executable` 替换为管理器可执行文件。
- `$package` 替换为包名。
- 独立的 `$args` 会展开为多个 argv 元素，避免把参数拼成一个字符串。
- `commands.installed` 是完整 argv，可以是管理器命令，也可以是独立脚本；它不会自动加上 `executable`。
- 普通管理器子命令缺少可执行文件时，若首个元素是 `install`、`uninstall`、`update`、`upgrade` 等动作，会自动前置管理器可执行文件；以 `sudo` 开头的完整命令保持原样。

安装检查的退出码语义：

- `0`：已安装。
- `1`：未安装，可在计划中生成安装操作。
- 其他退出码：检查失败，停止执行。

未配置 `commands.installed` 时，dotkit 每次执行幂等安装命令，并把漂移状态标记为未知。由于无法确认包是否由 dotkit 首次安装，这种记录不会在 `unapply` 时自动卸载。

检测阶段会实际执行已配置的安装检查：退出码 `0` 时显示“已安装”并在执行阶段记录所有权，`1` 时显示“未安装”并按需生成安装操作；检查命令缺失时显示“状态未知”，执行时使用幂等安装，不把猜测写成已安装或未安装。

`init` 生成的新配置会为 `brew`、`pacman`、`scoop` 和 `npm` 预置 `commands.installed`。`winget` 的 `list` 退出码不能可靠区分“已安装”和“未找到”，因此没有伪造一个检测命令；使用 `winget` 时需要通过脚本或后续批量检测适配器提供可靠结果。

`apply` 的执行顺序为：`pre_install` Hook、包安装与配置部署、`post_install` Hook。`unapply` 的执行顺序为：`pre_uninstall` Hook、配置恢复与包卸载、`post_uninstall` Hook。

## Hook

Hook 只支持四个生命周期阶段：`pre_install`、`post_install`、`pre_uninstall`、`post_uninstall`，不再为包和配置分别维护重复的 `pre_deploy`/`post_deploy`：

```yaml
- name: app
  hooks:
    pre_install:
      - run: ./.dotkit/hooks/example/pre-install.sh
        interactive: false
        timeout: 30s
        working_dir: ~/.config
        env:
          EXAMPLE: value
    post_install:
      - run: defaults write com.example.app ExampleKey -bool true
        continue_on_error: true
    pre_uninstall:
      - run: ./.dotkit/hooks/example/pre-uninstall.sh
    post_uninstall:
      - run: ./.dotkit/hooks/example/post-uninstall.sh
```

默认工作目录是仓库根目录，默认超时为 `60s`。`working_dir` 支持 `~`，相对路径相对于仓库根目录。`run` 以 `./` 或 `../` 开头且指向仓库内脚本时，脚本位置按仓库根目录解析，脚本自身仍以 `working_dir` 作为当前目录执行，因此修改 `working_dir` 不会导致仓库 Hook 返回 127。`continue_on_error: true` 只跳过当前失败的 Hook；默认失败立即停止。

每次 Hook 执行都会把最近结果写入 `.dotkit/.state/state.yaml`，记录应用、阶段、命令、执行时间、是否成功及错误信息。`continue_on_error` 跳过失败并继续执行时也会保留该失败记录；后续 TUI 会读取这些记录展示上次执行状态。

## 加密

### 规则与状态

加密适配器设置保留在 `.dotkit/config.yaml`，不再维护应用级文件清单。是否加密直接写在 `config` 规则上：

```yaml
# .dotkit/config.yaml
encryption:
  magic_header: age-encryption.org/v1
  run:
    - ./.dotkit/hooks/encryption/age.sh
    - "{action}"
    - "{file}"
  timeout: 60s
  session:
    env: BW_SESSION
    interactive: false
    command:
      - ./.dotkit/hooks/encryption/bw-keychain.sh
    # Native bw unlock alternative:
    # interactive: true
    # command:
    #   - bw
    #   - unlock
    #   - --raw
    timeout: 2m
```

```yaml
# .dotkit/applications/app.yaml
- name: app
  config:
    - source: .configs/ghostty/themes
      exclude:
        - omniwm-dark
      targets:
        darwin: ~/.config/ghostty/themes
        linux: ~/.config/ghostty/themes
    - source: .configs/ghostty/themes/omniwm-dark
      encrypt: true
      targets:
        darwin: ~/.config/ghostty/themes/omniwm-dark
        linux: ~/.config/ghostty/themes/omniwm-dark
```

`encrypt: true` 是加密策略，文件头是当前状态。dotkit 读取每个加密规则中文件的第一行，与 `magic_header` 精确比较；匹配即为已加密，不匹配按明文处理。手工修改规则会直接生效。

- 文件规则只处理该文件。
- 目录规则处理目录内所有普通文件，并跳过 `exclude` 中的文件或子目录。
- 多个应用声明同一加密源时会合并登记；同一路径按完整路径去重。

加密和解密都原地替换文件，不生成额外后缀，也不保存明文副本。临时文件会保留原权限和执行位；只有输出文件头符合预期时才替换原文件。

### 命令行为

不带路径运行时，命令扫描所有 `encrypt: true` 规则并按文件头分类：

- `dotkit encrypt` 只加密明文文件，已经包含密文头的文件跳过。
- `dotkit decrypt` 只解密密文文件，明文文件跳过。

只有需要改变状态的文件会交给加密适配器，因此重复执行不会再次加密或解密。可以先用 `--dry-run` 查看分类结果。

指定路径时只处理这些文件：

- `dotkit encrypt PATH...` 原地加密文件并自动更新所属应用的规则。文件已经是密文时不会重复加密，但仍会检查并补齐规则。文件属于多个应用时，会更新所有覆盖它的应用。
- `dotkit decrypt PATH...` 只接受已配置的密文文件，原地解密后保留 `encrypt: true`；后续无参数加密仍会识别它，并在明文时重新加密。

`dotkit encrypt PATH...` 自动生成规则的方式：

- 已存在源路径相同的规则：设置 `encrypt: true`，保留其余字段与模板后缀。
- 只被目录规则覆盖：在该目录规则的 `exclude` 中加入文件的相对路径，再追加一条单文件规则。新规则设置 `encrypt: true`，继承目录规则的 `targets` 和 `permissions`；源路径保留 `.tmpl` 后缀时继续按模板部署。
- 同时存在精确规则和覆盖它的目录规则：精确规则改为加密，目录规则补 `exclude`，不重复生成文件规则。
- 同时被多个目录规则覆盖：无法确定继承哪一份配置，命令报错并保留配置文件不变，需要先手动拆分。
- 文件不属于任何应用配置源：无法自动登记，命令报错。

`dotkit edit PATH` 编辑已配置的加密文件时会先原地解密，编辑器成功退出后加密回原文件；如果文件原本未加密，则保持明文。

### 部署

`apply` 从不改写仓库密文：

- 普通文件：解密到临时文件，再原子复制到目标。
- `.tmpl` 文件：先解密临时副本，再渲染并原子写入目标。
- 加密规则中的文件已经原地解密时，直接使用当前明文部署，不再调用解密适配器；之后重新加密会使部署摘要变化并在下次 `apply` 更新目标。
- 目录规则按文件处理并跳过 `exclude`；被排除的加密文件由独立规则部署，两种规则不会争用同一目标。

### 适配器

适配器是一个接收 `{action}` 和 `{file}` 的命令模板。`{action}` 为 `encrypt` 或 `decrypt`，`{file}` 是绝对临时文件路径；脚本必须原地修改该文件，成功退出码为 `0`，不负责密钥管理。

```yaml
encryption:
  magic_header: age-encryption.org/v1
  run:
    - ./.dotkit/hooks/encryption/age.sh
    - "{action}"
    - "{file}"
  timeout: 60s
```

脚本路径相对于仓库根目录解析，也可使用绝对路径或 PATH 中的可执行文件。

dotkit 每次先把输入复制到目标同目录临时文件，脚本成功并通过文件头检查后再原子替换目标。操作前写入 `.dotkit/.state/checkpoint.yaml`，完成后再清除；中断后根据目标摘要和临时文件摘要判断实际状态，无法确认时拒绝覆盖并保留检查点供人工检查。

### 会话授权

`encryption.session` 用于在真正需要加解密时获取适配器所需的会话环境变量。TUI 中只有按回车开始执行计划后，且计划确实需要解密密文时才授权一次；批准后的会话只保存在当前进程内存中，并复用于本次计划的所有解密和模板检查。未授权前的状态检查不会为了核对加密模板而调用适配器，相关项会保持待检查状态，执行计划时再完成核对。

```yaml
encryption:
  session:
    env: BW_SESSION
    interactive: false
    command:
      - ./.dotkit/hooks/encryption/bw-keychain.sh
    # Native bw unlock alternative:
    # interactive: true
    # command:
    #   - bw
    #   - unlock
    #   - --raw
    timeout: 2m
```

- `session.env` 默认是 `BW_SESSION`。环境变量已有非空值时直接复用，不执行命令。
- `session.interactive` 默认为 `false`，解锁命令以非交互方式执行；设为 `true` 时 TUI 会临时释放终端。
- 环境变量缺失时才执行 `session.command`。命令的标准输出会去掉末尾换行后作为会话值，不会写入日志、状态或命令行参数；标准错误和密码提示保留给终端显示。在 TUI 中执行时会临时释放终端，因此 `bw` 等工具可以正常交互。
- 同一个计划只执行一次授权命令，后续所有加解密操作复用该会话。
- 未配置 `session`，或 `session` 中没有配置 `command` 时，dotkit 不会调用 `bw unlock` 或其他解锁命令，只允许使用环境中已有的 `BW_SESSION`；直接通过 `DOTKIT_AGE_PUBLIC_KEY` 或 `DOTKIT_AGE_PRIVATE_KEY` 提供密钥的方式仍然有效。
- `dotkit encrypt`、`dotkit decrypt` 和 `dotkit edit` 在需要调用加密适配器时也使用同一套会话授权逻辑。

### Bitwarden Keychain 解锁脚本

`init` 会写入 `.dotkit/hooks/encryption/bw-keychain.sh`，它只负责从 macOS Keychain 读取主密码并执行 `bw unlock --raw`。默认配置的 `session.command` 直接调用它，因此不需要在 zsh 中维护解锁函数，也不依赖交互式 Shell。

脚本读取 Keychain 服务 `bw-duriantouch`、账号为当前 `$USER` 的主密码，再通过 `bw unlock --passwordfile <(...)` 交给 Bitwarden CLI；密码不会出现在命令行参数中。可以手动调用：

```bash
./.dotkit/hooks/encryption/bw-keychain.sh
```

`bw-keychain.sh` 只读取 Keychain 中已保存的主密码并解锁；没有保存主密码时会直接失败。

### 仓库自带的 age 脚本

`.dotkit/hooks/encryption/age.sh` 已实现上面的 `encrypt/decrypt` 接口，并使用 `age-keygen` 生成的公钥和私钥。密钥不会写入仓库或状态目录。

直接通过环境变量提供密钥：

```bash
export DOTKIT_AGE_PUBLIC_KEY="$(age-keygen -y key.txt)"
dotkit encrypt .configs/app/secret

export DOTKIT_AGE_PRIVATE_KEY="$(awk '/^AGE-SECRET-KEY-/{print}' key.txt)"
dotkit decrypt .configs/app/secret
```

也可以从 Bitwarden 安全笔记读取默认名为 `age-main` 的条目，字段名为 `public_key` 和 `private_key`：

```bash
export BW_SESSION="$(bw unlock --raw)"
dotkit decrypt .configs/app/secret
```

配置了 `encryption.session` 时，在 TUI 中按回车执行计划或运行加解密命令即可触发授权，`age.sh` 只读取 dotkit 注入或环境中已有的 `BW_SESSION`，不会自己执行 `bw unlock`；默认会话命令由 `bw-keychain.sh` 负责。

Bitwarden 模式需要 `bw` 和 `jq`。可用以下环境变量覆盖默认值：

- `DOTKIT_AGE_BW_ITEM`：Bitwarden 条目名，默认 `age-main`。
- `DOTKIT_AGE_BW_PUBLIC_FIELD`：公钥字段名，默认 `public_key`。
- `DOTKIT_AGE_BW_PRIVATE_FIELD`：私钥字段名，默认 `private_key`。

脚本先在同一目录创建临时密文/明文，再原子替换输入文件，成功后保持原文件权限。对应 `age`、`bw` 或 `jq` 未安装时，脚本会在修改文件前直接失败。

## add、edit 与 unapply 的边界

### add

```bash
dotkit add ~/.config/ghostty/config --name ghostty --permissions 0644
dotkit add ~/.config/ghostty/config --replace
dotkit add ~/.config/app/config.tmpl --replace
```

- 从实际路径推断应用名；`--name` 可覆盖。
- 默认复制到 `.configs/<应用名>/...`，登记当前平台目标，并保留文件权限。
- `.tmpl` 后缀保留在仓库源中；未指定 `--target` 时，部署目标自动移除该后缀。
- `~/.config/<应用名>/...` 下的文件或目录会保留相对层级，例如 `~/.config/ghostty/themes/omniwm-dark` 保存为 `.configs/ghostty/themes/omniwm-dark`。
- 登记应用后自动把应用名加入全局 `host` 对应的本机声明 `applications.include`；再次登记会补齐缺失的 include，但不会产生重复项。
- 仓库源已存在时询问 `overwrite/rename/cancel`；`--on-conflict` 可指定策略，重命名支持多版本共存。
- 普通 `add` 只登记，不修改实际目标。
- `--replace` 只部署该 dotfile，不运行包操作，也不运行应用 Hook。
- `add` 不读取或修改已有 `packages` 节点。

### edit

`edit` 接受已登记目标、源文件或目录内文件。未登记的路径会提示先执行 `dotkit add`。

### list-file

`list-file` 输出所选应用在当前平台上会部署的目标文件绝对路径，排序并去重后每行一个，可直接传给 `dotkit edit`。目录规则按部署语义展开，应用 `exclude`，并把 `.tmpl` 映射为去除后缀后的部署路径；命令只读取配置和源文件，不修改状态或目标文件。

- `-f/--host` 可重复使用，多个主机文件中的应用取并集并去重；不传时按当前机器事实匹配主机。
- 没有可列出的目标时输出为空并以状态码 `0` 退出。
- 源文件缺失或目录内模板部署名冲突时返回错误。

在 Zsh 中可直接生成数组：

```zsh
managed=("${(@f)$(dotkit list-file -f .dotkit/hosts/macbook.yaml -f .dotkit/hosts/laptop.yaml)}")
```

在 Bash 中可使用：

```bash
mapfile -t managed < <(dotkit list-file -f .dotkit/hosts/macbook.yaml -f .dotkit/hosts/laptop.yaml)
```

### vim-wrapper

`vim-wrapper` 输出一段 Zsh 函数，可直接加载到当前 Shell：

```zsh
eval "$(dotkit vim-wrapper)"
```

运行后会列出 `.dotkit/hosts` 下的主机声明文件并进入多选界面：`空格` 切换选中，`/` 过滤，`回车` 确认；默认选中全部 hosts 文件。交互界面输出到终端，标准输出只保留生成的脚本，因此可直接配合 `eval "$( ... )"` 使用。

生成内容会把仓库根路径 `dotkit_root` 和选中的 hosts 文件写入脚本顶部的 `dotkit_host_files` 数组，再定义 `vim` 包装函数，不会展开写入目标文件列表。函数在传入单个普通文件参数时，会用这些 hosts 文件调用 `dotkit list-file`，命中的目标交给 `dotkit edit`；其他情况原样执行 `command vim "$@"`。多文件或带 Vim 参数的命令不会经过 `dotkit edit`。

- `-f/--host` 可重复使用，直接指定一个或多个 hosts 文件并跳过交互；`--root` 指定仓库根目录。
- `--all` 使用全部 hosts 文件并跳过交互，适合脚本或非交互环境。
- `dotkit_host_files` 可在生成后手动调整；修改 hosts 选择后需要重新执行 `vim-wrapper`。
- 目标文件由 `vim` 包装函数实时调用 `list-file` 获取，新增或修改 dotfile 后无需重新生成脚本。

### unapply

```bash
dotkit unapply -f .dotkit/hosts/macbook.yaml --dry-run
dotkit unapply -f .dotkit/hosts/macbook.yaml
dotkit unapply -f .dotkit/hosts/macbook.yaml --force --yes
```

- `unapply` 是 `apply` 的逆向操作。
- 默认同时恢复或移除 dotfile，并卸载所选应用声明的软件包，不再区分软件包是否由 dotkit 安装。即使状态文件中没有包记录，也会根据当前选中的应用声明生成卸载计划。
- 仍被其他主机或应用引用的共享包不会卸载，只解除本机管理记录；界面显示“已解除管理”并说明原因。
- TUI 始终展示所选应用的完整声明；没有部署记录或没有需要执行的操作时，配置显示“已恢复”，软件包显示“已卸载”，共享项显示“已保留”，不会从列表中消失。
- `--skip-packages` 只恢复配置并保留软件包；`--skip-config` 只卸载软件包，不恢复配置。
- 不删除应用声明、主机声明或仓库源文件，不修改 `applications/` 和 `hosts/`。
- 目标被其他主机共享或部署后被用户修改时默认拒绝；`--force` 先把当前内容备份到状态目录，再执行移除或恢复。
- 若部署前存在原文件，会从状态目录中的备份恢复；否则移除 dotkit 创建的目标。

## 状态与安全检查

`.dotkit/.state/` 保存：

- 运行锁；
- 文件所有权、权限、模板对应的渲染结果和内容摘要；
- 包所有权、引用主机和来源；
- Hook 最近一次执行阶段、命令、时间、成功状态及错误信息；
- 部署前备份；
- 加密操作检查点。

所有实际修改命令在取得锁后执行。计划生成不写入状态，`--dry-run` 不创建状态目录。包安装、Hook、文件部署和恢复失败时默认停止，便于修正后安全重跑。

## 开发与测试

```bash
cd dotkit-src
go test ./...
go vet ./...
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build ./...
```

测试覆盖全局 `workdir`、各 `init` 分支、原始 YAML 写法、选择器并集、依赖与排除、包管理器优先级、`installed` 退出码、三种部署、权限保留、加密中断恢复、`add` 不产生包操作、`unapply` 不修改配置定义，以及 macOS/Linux 上的真实文件操作。Windows 保持编译和适配器边界测试。
