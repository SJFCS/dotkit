# dotkit 完整字段示例

只生成配置计划，不安装软件包、不修改文件：

```bash
go run ./cmd/dotkit apply \
  --root examples \
  -f examples/.dotkit/hosts/example.yaml \
  --skip-packages \
  --dry-run
```
