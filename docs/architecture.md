# dotkit 架构

`dotkit` 是单进程命令行工具。`internal/cli` 作为组合根，把配置、选择器、执行引擎、状态存储和 TUI 连接起来；领域模块不反向依赖 CLI 或 TUI。

> 图中 `A --> B` 表示 `A` 依赖或调用 `B`；虚线表示运行时读写或外部进程调用。

## 模块架构

```mermaid
flowchart TB
    User(["用户 / 终端"])

    subgraph Entry["入口与组合根"]
        Main["cmd/dotkit<br/>进程入口"]
        CLI["internal/cli<br/>命令编排 · 会话生命周期<br/>计划执行 · TUI 适配"]
    end

    subgraph Presentation["交互与展示"]
        TUI["internal/tui<br/>Dashboard · Init Wizard<br/>Theme · Log"]
    end

    subgraph Domain["配置与领域能力"]
        Planner["internal/planner<br/>Operation 模型 · 分组 · 计划渲染"]
        Config["internal/config<br/>Schema · 加载校验 · 路径解析<br/>YAML 编辑 · 加密规则"]
        Selector["internal/selector<br/>平台 · 主机 · 依赖筛选"]
        Deploy["internal/deploy<br/>symlink · copy · template<br/>备份 · 权限 · 同步检测"]
        Crypto["internal/crypto<br/>加解密 · 文件头校验<br/>检查点恢复"]
        Packages["internal/packages<br/>安装检测 · 包管理器适配"]
        Hooks["internal/hooks<br/>Hook 命令准备与执行"]
    end

    subgraph Foundation["基础设施与持久化"]
        State["internal/state<br/>state.yaml · 所有权 · 摘要<br/>lock · backup · checkpoint"]
        FS["internal/fsutil<br/>摘要 · 复制 · 原子写 · 替换"]
        Facts["internal/facts<br/>本机事实采集"]
    end

    subgraph External["外部边界"]
        Repo[("dotfile 仓库<br/>.dotkit/config.yaml<br/>applications · hosts · hooks")]
        Disk[("本机文件系统<br/>$HOME · 目标路径 · .dotkit/.state")]
        Tools[("外部进程<br/>git · 包管理器 · 加密适配器")]
    end

    User --> Main
    Main --> CLI

    CLI --> TUI
    CLI --> Planner
    CLI --> Config
    CLI --> Selector
    CLI --> Deploy
    CLI --> Crypto
    CLI --> Packages
    CLI --> Hooks
    CLI --> State
    CLI --> FS
    CLI --> Facts

    Planner --> Config
    Selector --> Config
    Deploy --> Config
    Deploy --> Crypto
    Deploy --> Planner
    Deploy --> State
    Deploy --> FS
    Crypto --> Config
    Crypto --> State
    Crypto --> FS
    Packages --> Config
    Hooks --> Config
    Config --> FS
    State --> FS

    Config -.->|读取 / 编辑| Repo
    CLI -.->|init / git clone| Repo
    State -.->|持久化| Disk
    Deploy -.->|写入目标| Disk
    Packages -.->|执行命令| Tools
    Hooks -.->|执行命令| Tools
    Crypto -.->|调用适配器| Tools
```

## 模块职责

| 模块                | 职责                                                                                                     |
| ------------------- | -------------------------------------------------------------------------------------------------------- |
| `cmd/dotkit`        | 创建 `cli.App`，处理进程退出码。                                                                         |
| `internal/cli`      | 注册命令、加载仓库、选择应用、生成操作计划、协调 TUI/纯文本模式、持有锁并执行操作。                      |
| `internal/tui`      | Bubble Tea/Huh 交互界面；通过 `DashboardExecutor` 和 `InitExecutor` 回调驱动业务，不直接依赖其他内部包。 |
| `internal/planner`  | 定义 `Operation`、稳定 ID、分组规则和彩色树状计划输出。                                                  |
| `internal/config`   | 解析和校验 YAML，解析仓库路径与目标路径，维护配置及加密规则。                                            |
| `internal/selector` | 按本机事实匹配主机，按平台和依赖选择应用。                                                               |
| `internal/deploy`   | 执行三种部署模式，保留权限，处理备份、模板渲染、加密复制和同步判断。                                     |
| `internal/crypto`   | 基于配置文件头识别密文，调用外部加解密适配器，并通过检查点保证替换可恢复。                               |
| `internal/packages` | 生成包管理器命令，复用 `commands.installed` 检测安装状态。                                               |
| `internal/hooks`    | 展开命令模板、解析相对可执行文件并管理 Hook 子进程。                                                     |
| `internal/state`    | 作为状态数据源，持久化文件/包/Hook 记录、所有权、备份与加密检查点，并提供运行锁。                        |
| `internal/fsutil`   | 提供摘要、复制、备份、原子写入和跨平台路径替换等底层能力。                                               |
| `internal/facts`    | 采集当前机器的用户、系统、发行版、主机名和架构。                                                         |

## 核心生命周期

| 流程              | 主链路                                                                                                                         |
| ----------------- | ------------------------------------------------------------------------------------------------------------------------------ |
| `init`            | `cli` -> `tui` 或命令行参数 -> 本地初始化或 Git clone -> 写入仓库配置、主机声明与 age 脚本 -> 保存全局 `workdir` 和本机 host。 |
| `apply`           | 加载配置并选择应用 -> TUI 检测或直接构建计划 -> 获取锁并恢复检查点 -> 按应用执行 Hook、软件包和配置 -> 持久化状态。            |
| `unapply`         | 根据选择器生成撤销计划 -> 恢复或移除已部署配置 -> 卸载或释放软件包 -> 执行卸载 Hook -> 更新状态。                              |
| `encrypt/decrypt` | 确定目标文件或扫描已登记的加密规则 -> 写入临时文件 -> 调用适配器并校验文件头 -> 检查点保护下替换原文件。                       |

## 设计边界

- **计划与执行分离**：`planner.Operation` 描述要做什么，执行引擎才修改文件、软件包和状态；`--dry-run` 不落盘。
- **单一写入协调者**：所有修改型流程由 `internal/cli` 获取锁，并通过 `state.Store` 统一保存状态。
- **UI 与业务解耦**：`internal/tui` 只接收展示数据和执行回调，因此业务层可以切换为纯文本输出而不依赖交互组件。
- **文件安全替换**：配置与加密写入先落到临时文件，再通过 `fsutil` 原子替换；覆盖已有目标前先做所有权、摘要和备份检查。
- **可恢复的加密操作**：`checkpoint.yaml` 在替换前后记录摘要，异常中断后由 `crypto.Manager.Recover` 判断完成、回滚或保留现场。
- **外部能力进程化**：Git、包管理器和加解密适配器都通过子进程调用，核心代码不绑定具体工具实现。
