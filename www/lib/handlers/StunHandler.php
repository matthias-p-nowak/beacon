<?php

final class StunHandler
{
    public static function handle(Config $config): void
    {
        Http::jsonResponse(200, ['stun_servers' => $config->get('stun_servers', [])]);
    }
}
