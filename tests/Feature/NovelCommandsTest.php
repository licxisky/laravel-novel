<?php

namespace Tests\Feature;

use Illuminate\Http\Client\RequestException;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Storage;
use Tests\TestCase;

class NovelCommandsTest extends TestCase
{
    protected function setUp(): void
    {
        parent::setUp();

        Http::preventStrayRequests();
    }

    public function testDownloadKeepsTheOriginalStorageLocationAndDefaults(): void
    {
        $this->assertSame(storage_path('app'), config('filesystems.disks.local.root'));
        $disk = Storage::fake('local');
        Http::fake(['https://www.qu.la/book/1' => Http::response('<h1>第一本</h1>')]);

        $this->artisan('novel:get')->assertSuccessful();

        Http::assertSentCount(1);
        $this->assertSame('<h1>第一本</h1>', $disk->get('novel/www.qu.la/0/1.html'));
    }

    public function testDownloadUsesStepAndIncludesLastNumberAcrossDirectories(): void
    {
        $disk = Storage::fake('local');
        Http::fake([
            'https://books.test/book/999' => Http::response('<p>甲</p>'),
            'https://books.test/book/1001' => Http::response('<p>乙</p>'),
        ]);

        $this->artisan('novel:get https://books.test/book 999 1001 2')->assertSuccessful();

        Http::assertSentCount(2);
        $this->assertSame('<p>甲</p>', $disk->get('novel/books.test/0/999.html'));
        $this->assertSame('<p>乙</p>', $disk->get('novel/books.test/1/1001.html'));
    }

    public function testFailedRequestDoesNotReplaceAnExistingPage(): void
    {
        $disk = Storage::fake('local');
        $disk->put('novel/books.test/0/1.html', '原始网页');
        Http::fake(['https://books.test/book/1' => Http::response('未找到', 404)]);

        $this->expectException(RequestException::class);

        try {
            $this->artisan('novel:get https://books.test/book/')->run();
        } finally {
            $this->assertSame('原始网页', $disk->get('novel/books.test/0/1.html'));
        }
    }

    public function testAnalyseLeavesDownloadedPagesUntouched(): void
    {
        $disk = Storage::fake('local');
        $disk->put('novel/books.test/1/1234.html', '原始网页');

        $this->artisan('novel:analyse https://books.test/book/ 1234 1236 2')->assertSuccessful();

        $this->assertSame('原始网页', $disk->get('novel/books.test/1/1234.html'));
        Http::assertNothingSent();
    }
}
