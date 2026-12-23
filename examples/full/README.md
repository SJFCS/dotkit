# dotkit 完整字段示例

这个目录是一个可以直接作为 `--root` 使用的完整 dotfile 仓库，覆盖以下 YAML 的全部字段：

- `.dotkit/config.yaml`：项目目录、软件包管理器、部署策略、Hook 默认值、加密适配器
- `.dotkit/applications/`：应用元数据、依赖、软件包、配置规则和四类 Hook
- `.dotkit/hosts/`：主机匹配条件、应用选择器、显式 include/exclude

配置规则覆盖普通文件、`.tmpl` 模板，以及权限、排除项、平台目标和加密开关。所有内容都部署为普通文件。

## 结构

```text
examples/full/
├── .configs/
│   ├── example/
│   │   ├── generated.conf.tmpl
│   │   ├── main.conf
│   │   └── secrets/token
│   └── example-base/base.conf
└── .dotkit/
    ├── applications/
    │   ├── example-base.yaml
    │   └── example.yaml
    ├── hosts/example.yaml
    ├── hooks/encryption/
    │   ├── age.sh
    │   └── bw-keychain.sh
    └── config.yaml
```

## 验证

只生成配置计划，不安装软件包、不修改文件：

```bash
go run ./cmd/dotkit apply \
  --root examples/full \
  -f examples/full/.dotkit/hosts/example.yaml \
  --skip-packages \
  --dry-run
```

示例中的 `example-cli`、`example-base` 和 `~/Library/Application Support/example` 等路径都是占位值，实际使用前应替换为自己的包名和应用目标。

`encrypt: true` 是加密策略，文件头才表示当前是否已加密。示例源文件保持明文，方便阅读；复制示例后可使用 `dotkit encrypt` 加密。
