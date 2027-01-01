# tailfiles

基于 Go 标准库的轻量 Web 文件管理器，用于通过 Tailscale 在浏览器里查看、上传、下载和删除 `~` 与 `/tmp` 下的文件。

## 功能

- 根目录白名单：默认 `~` 与 `/tmp`，其他路径与逃逸 symlink 一律拒绝
- 浏览文件夹、面包屑导航、根目录快捷入口
- 上传单个或多个文件，支持页面拖拽上传、拖到文件夹行上传到该文件夹，并显示进度条
- 按文件名或修改时间（新→旧 / 旧→新）排序，表头点击与工具栏下拉可选，偏好保存在浏览器本地
- 置顶（pin）文件夹：固定在列表顶部，最多 30 个，持久化到 `~/.config/tailfiles/pins.json`（可用 `TAILFILES_PINS_FILE` 覆盖）；根目录页与默认 `~`/`/tmp` 合并显示在同一顶部区域
- 一键归档：把当前目录所有条目（不含 `archived` 自身）移动到 `./archived/`，重名自动编号，已置顶路径同步更新
- 在线查看常见文件：文本、图片、PDF、音视频；HTML/SVG/JS 等主动内容强制降级为 `text/plain`
- 下载文件、新建文件夹、删除文件或目录
- 默认只监听本机 `127.0.0.1:8788`，可通过 `--listen` 指定 Tailscale 地址
- 结构化日志（`log/slog`）

## 构建与测试

```sh
make check
make build
```

需要 `GOPROXY=https://goproxy.cn`，Makefile 已内置。

## 运行

```sh
./bin/tailfiles --listen 127.0.0.1:8788 --roots ~,/tmp
# 或只通过 Tailscale 访问：
./bin/tailfiles --listen 100.x.y.z:8788 --roots "$HOME,/tmp"
```

参数：

- `--listen`：监听地址，默认 `127.0.0.1:8788`（Tailscale 场景填本机 Tailscale IP）
- `--roots`：逗号分隔的允许根目录，默认 `~,/tmp`
- 环境变量 `TAILFILES_PINS_FILE`：覆盖置顶列表文件路径，默认 `~/.config/tailfiles/pins.json`
- `--version`：打印版本

## HTTP API

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/` | Web UI |
| GET | `/api/list?path=/abs/path[&sort=name\|date][&order=asc\|desc]` | 列出目录（含 `pins` / `pin_limit`）；`path=/` 返回虚拟根目录 |
| GET | `/api/pins` | 列出已置顶且仍存在的文件夹 |
| POST | `/api/pin` | 表单字段 `path`；置顶文件夹，最多 30 个 |
| POST | `/api/unpin` | 表单字段 `path`；取消置顶 |
| POST | `/api/archive` | 表单字段 `path`；把目录内条目移动到 `path/archived/` |
| GET | `/api/view?path=/abs/path[&download=1]` | 在线查看或下载文件，支持 Range |
| POST | `/api/upload?path=/abs/dir` | `multipart/form-data`，字段名 `file` |
| POST | `/api/mkdir` | 表单字段 `path`、`name` |
| POST | `/api/delete` | 表单字段 `path` |

## 安全边界

- 所有路径都通过 `filepath.EvalSymlinks` 解析后校验是否位于白名单根目录内
- 根目录本身不可删除
- 上传文件名只保留 basename，写入同目录临时文件后 `os.Rename` 原子替换
- 在线查看响应带 `X-Content-Type-Options: nosniff`，主动内容按纯文本返回
- 默认只绑定 Tailscale IP，避免直接暴露到局域网

## 许可证

[Apache License 2.0](LICENSE)
