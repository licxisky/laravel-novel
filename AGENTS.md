# Repository Guidelines

## 项目结构

后端使用 Go 1.26 和 SQLite。入口和命令行在 `main.go` ，网页路由在 `server.go` ，模板在 `web/templates/` 。书源规则、目录和任务分别在 `source.go` 、`collect.go` 和 `jobs.go` 。数据库结构在 `database/schema.sql` 。前端使用 JavaScript、Sass 和 Vite。

## 本地开发与构建

需要 Go 1.26 或更新版本和 C 编译器。保留已有的 `.env` 和数据库文件。首次执行 `npm ci && npm run build` 。在根目录执行 `go run .` 启动网站，`go run . demo` 启动本机示例站。前端修改后运行 `npm run build` ，也可使用 `npm run watch` 监听变化。命令行沿用 `novel:动词` ，例如 `go run . novel:sync --due` 。

## 代码风格与测试

Go 代码用 gofmt 格式化，其他文件按 `.editorconfig` 设置。修复缺陷先在对应的 `_test.go` 文件增加测试。采用临时数据库和本地模拟网页，避免读写真实用户数据或访问第三方站点。完成后运行 `go test ./...` 和 `go vet ./...` ，涉及并发时另跑 `go test -race ./...` 。

## 提交与拉取请求

本项目的提交标题不需要任务编号。采用 `<类型>: <中文描述>` 格式，类型限 `feat`、`fix`、`refactor`，句末不加标点。

拉取请求中说明改动原因，有对应任务时关联任务，并列出验证命令和结果。修改命令输出时附上前后对比，修改页面时附截图。请勿提交本地配置或下载的网页。
