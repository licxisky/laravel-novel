<?php

namespace Tests\Unit;

use App\User;
use PHPUnit\Framework\TestCase;

class UserTest extends TestCase
{
    public function testUserHidesCredentialsWhenSerialized(): void
    {
        $user = new User;
        $user->setRawAttributes([
            'name' => 'Reader',
            'password' => 'hash',
            'remember_token' => 'remember',
            'api_token' => 'token',
        ]);

        $this->assertSame(['name' => 'Reader'], $user->toArray());
    }
}
