# Laravel 小说网页下载工具

本项目使用 Laravel 13。通过命令行按编号抓取网页，保存原始 HTML。下载命令可独立运行，无需配置数据库或构建前端。

## 本地启动

需要 PHP 8.3 或更高的 8.x 版本和 Composer 2。先运行 `php -v` 和 `composer --version` 确认版本。若 Apple 芯片的 Mac 同时安装了多个 Homebrew PHP 版本，可在当前终端优先使用新版。

```sh
export PATH="/opt/homebrew/opt/php/bin:/opt/homebrew/bin:$PATH"
```

在项目根目录安装依赖并查看命令帮助。已有本地配置时保留原应用密钥。

```sh
composer install
if [ ! -f .env ]; then
    cp .env.example .env
    php artisan key:generate
fi
php artisan help novel:get
```

新环境默认使用 SQLite、文件缓存、文件会话和同步队列。若要使用用户表，在新环境执行 `php artisan migrate` 并按提示创建数据库。已有数据库继续使用原连接配置和原迁移记录，无需重建表。

运行 `php artisan serve` 后打开 <http://localhost:8000> 查看欢迎页。

## 下载网页

```sh
php artisan novel:get <基础网址> <起始编号> <结束编号> <步长>
php artisan novel:analyse <基础网址> <起始编号> <结束编号> <步长>
```

默认基础网址为 `https://www.qu.la/book/` ，其余三个参数默认为 1。仅访问有权下载的网站。**步长必须为正整数**，否则循环可能无法结束。

例如，若本机的 8080 端口提供了编号为 999 和 1001 的网页，可运行以下命令。

```sh
php artisan novel:get http://127.0.0.1:8080/book/ 999 1001 2
```

程序依次请求这两个编号，并将内容保存到以下位置。

```text
storage/app/novel/127.0.0.1/0/999.html
storage/app/novel/127.0.0.1/1/1001.html
```

下载成功会覆盖相同路径的文件。请求失败会中断当前批次。迁移后仍沿用原来的存储目录，旧网页无需搬移。`novel:analyse` 目前只计算文件路径，尚未解析内容。

## 验证与构建

```sh
vendor/bin/phpunit
vendor/bin/pint --test
```

下载测试使用模拟网页和独立的测试目录。前端使用 Vite，开发环境可使用 Node.js 24 和 npm。

```sh
npm ci
npm run dev     # 构建一次
npm run watch   # 监听变更
npm run hot     # 启动开发服务器
npm run build   # 生产构建，也支持 npm run prod
```

构建产物位于 `public/build/` 目录。请勿提交本地配置、数据库、下载内容或构建产物。
