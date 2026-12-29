# Repository Guidelines

## 项目结构

本项目使用 Laravel 13。小说命令位于 `app/Console/Commands/` 下。

- `GetNovel` 实现 `novel:get`，按编号下载网页。默认使用本地存储，编号 1234 的页面保存路径为 `storage/app/novel/<主机名>/1/1234.html`
- `AnalyseNovel` 实现 `novel:analyse`，目前只计算文件路径，尚未解析网页。
- 网页路由见 `routes/web.php` 文件，页面模板放在 `resources/views/` 下。Vite 将 `resources/js/` 和 `resources/sass/` 中的源码编译到 `public/build/` 目录。

## 本地开发与构建

使用 PHP 8.3 或更高的 8.x 版本和 Composer 2。首次配置时在仓库根目录执行以下命令。已有 `.env` 文件时跳过复制和密钥生成步骤。

```sh
composer install                 # 安装锁定版本的 PHP 依赖
cp -n .env.example .env          # 保留已有的本地配置
php artisan key:generate         # 仅在新配置的 APP_KEY 为空时执行
php artisan serve                # 启动本地网站
```

在另一个终端运行 `php artisan help novel:get` 查看参数。下载时依次传入基础网址、起始编号、结束编号和步长。步长必须为正整数，否则循环可能无法结束。

修改前端时，先运行 `npm install` 安装依赖。用 `npm run dev` 构建一次，`npm run watch` 监听改动并重新构建，`npm run prod` 生成生产资源。

## 代码风格与命名

按 `.editorconfig` 使用 UTF-8 编码和 LF 换行，文件末尾保留换行。默认缩进 4 个空格，YAML 使用 2 个。PHP 遵循 StyleCI 的 Laravel 预设，按字母顺序排列导入项。类名使用大驼峰，方法名使用小驼峰。小说命令沿用 `novel:动词` 格式。

## 测试

使用 PHPUnit 12。将单元测试放在 `tests/Unit/` 下，将命令和网页的功能测试放在 `tests/Feature/` 下。测试类名以 `Test` 结尾，例如将 `NovelCommandsTest` 放在 `NovelCommandsTest.php` 中。测试方法名以 `test` 开头。

修复缺陷前先写能复现问题的测试。测试下载逻辑时使用本地样本，验证保存路径和文件内容。运行 `vendor/bin/phpunit` 执行全部测试，或追加 `--testsuite Feature` 只跑功能测试。仓库未设置最低覆盖率。

## 提交与拉取请求

本项目的提交标题不需要任务编号。采用 `<类型>: <中文描述>` 格式，类型限 `feat`、`fix`、`refactor`，句末不加标点。

拉取请求中说明改动原因，有对应任务时关联任务，并列出验证命令和结果。修改命令输出时附上前后对比，修改页面时附截图。请勿提交本地配置或下载的网页。
