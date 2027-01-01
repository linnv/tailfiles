# Changelog

## [0.2.1] - 2027-01-01T12:24:44+0800

### Changed
- 根目录页将置顶文件夹与默认 `~` / `/tmp` 合并到同一个顶部快捷区域（标题 `Pinned & Roots`），不再分成两块显示

## [0.2.0] - 2027-01-01T10:03:26+0800

### Added
- 目录列表支持按文件名或修改时间排序（`sort=name|date`、`order=asc|desc`），Web UI 表头与下拉均可切换并记住偏好
- 新增文件夹置顶功能（`/api/pin`、`/api/unpin`、`/api/pins`），置顶文件夹固定显示在列表顶部，最多 30 个，持久化到 `~/.config/tailfiles/pins.json`
- 新增一键归档（`/api/archive`），把当前目录条目移动到 `archived/` 子目录，重名自动编号，同步更新置顶路径
- 拖拽上传增强：拖到文件夹行可直接上传到该文件夹，页面任意位置拖拽上传保留

### Changed
- `/api/list` 响应新增 `pins`、`pin_limit`、`sort`、`order` 字段
- 版本号升至 0.2.0

## [0.1.0] - 2026-12-30T10:05:00+08:00

### Added
- 新增 `tailfiles` Go Web 文件管理器，支持 `~` 与 `/tmp` 根目录白名单
- 新增目录浏览、面包屑、根目录快捷入口与 Web UI
- 新增多文件上传、拖拽上传、进度条、新建文件夹、删除与下载
- 新增在线查看文本、图片、PDF、音视频，主动内容强制降级为纯文本
- 新增 `tailfiles.service` systemd user 服务，开机自动启动
