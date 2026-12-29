<?php

namespace Tests\Feature;

use App\User;
use Tests\TestCase;

class WebRoutesTest extends TestCase
{
    public function testHomeDisplaysTheWelcomePage(): void
    {
        $this->get('/')->assertOk()->assertViewIs('welcome');
    }

    public function testUserRequiresAuthentication(): void
    {
        $this->getJson('/api/user')->assertUnauthorized();
    }

    public function testUserReturnsTheAuthenticatedAccount(): void
    {
        $user = User::factory()->make();

        $this->actingAs($user, 'api')->getJson('/api/user')
            ->assertOk()
            ->assertJsonPath('email', $user->email)
            ->assertJsonMissingPath('password');
    }
}
