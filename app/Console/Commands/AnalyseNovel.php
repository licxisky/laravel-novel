<?php

namespace App\Console\Commands;

use Illuminate\Console\Attributes\Description;
use Illuminate\Console\Attributes\Signature;
use Illuminate\Console\Command;

#[Signature('novel:analyse {url=https://www.qu.la/book/} {start=1} {stop=1} {skip=1}')]
#[Description('计算小说网页的存储路径（尚未解析网页）')]
class AnalyseNovel extends Command
{
    public function handle(): int
    {
        $host = parse_url($this->argument('url'), PHP_URL_HOST);
        $start = (int) $this->argument('start');
        $stop = (int) $this->argument('stop');
        $skip = (int) $this->argument('skip');

        for ($i = $start; $i <= $stop; $i += $skip) {
            $path = 'novel/'.$host.'/'.intdiv($i, 1000).'/'.$i.'.html';
        }

        return self::SUCCESS;
    }
}
