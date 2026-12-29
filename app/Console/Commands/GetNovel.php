<?php

namespace App\Console\Commands;

use Illuminate\Console\Attributes\Description;
use Illuminate\Console\Attributes\Signature;
use Illuminate\Console\Command;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Log;
use Illuminate\Support\Facades\Storage;

#[Signature('novel:get {url=https://www.qu.la/book/} {start=1} {stop=1} {skip=1}')]
#[Description('获取小说')]
class GetNovel extends Command
{
    public function handle(): int
    {
        $baseUrl = rtrim($this->argument('url'), '/').'/';
        $host = parse_url($baseUrl, PHP_URL_HOST);
        $start = (int) $this->argument('start');
        $stop = (int) $this->argument('stop');
        $skip = (int) $this->argument('skip');

        for ($i = $start; $i <= $stop; $i += $skip) {
            $path = 'novel/'.$host.'/'.intdiv($i, 1000).'/'.$i.'.html';
            Log::info('开始下载小说网页', ['id' => $i, 'path' => $path]);

            $last = 0;
            $response = Http::withOptions([
                'progress' => function ($total, $downloaded) use ($i, &$last) {
                    if ($downloaded >= $last) {
                        $size = $total ?: '未知';
                        $this->output->write("\r<info>正在获取编号为 $i 的小说：$downloaded/$size</info>");
                        $last = $downloaded;
                    }
                },
            ])->get($baseUrl.$i)->throw();

            if (! Storage::put($path, $response->body())) {
                Log::warning('小说网页保存失败', ['id' => $i, 'path' => $path]);
                $this->warn(PHP_EOL."编号为 $i 的小说保存失败，路径 $path");
            } else {
                Log::info('小说网页保存成功', ['id' => $i, 'path' => $path, 'status' => $response->status()]);
                $this->info(PHP_EOL.'小说保存成功');
            }
        }

        return self::SUCCESS;
    }
}
