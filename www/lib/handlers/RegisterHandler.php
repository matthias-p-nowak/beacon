<?php

final class RegisterHandler
{
    public static function handle(Config $config, string $stateFile): void
    {
        $body = Http::jsonBody();

        foreach (['user', 'password', 'mode', 'client_id'] as $field) {
            if (!isset($body[$field]) || !is_string($body[$field]) || $body[$field] === '') {
                Http::errorResponse(400, "missing_field:$field");
                return;
            }
        }

        if (!isset($body['addresses']) || !is_array($body['addresses']) || count($body['addresses']) === 0) {
            Http::errorResponse(400, 'missing_field:addresses');
            return;
        }
        foreach ($body['addresses'] as $address) {
            if (!is_string($address) || $address === '') {
                Http::errorResponse(400, 'invalid_addresses');
                return;
            }
        }

        if (!in_array($body['mode'], ['sensor', 'server'], true)) {
            Http::errorResponse(400, 'invalid_mode');
            return;
        }

        $auth = Auth::authenticate($config, $body['user'], $body['password']);
        if (!$auth['ok']) {
            Logger::get()->warn('register_auth_failed', ['user' => $body['user'], 'error' => $auth['error']]);
            Http::errorResponse($auth['status'], $auth['error']);
            return;
        }

        $ttl = (int) $config->get('registration_ttl_seconds', 1800);
        $state = State::load($stateFile);
        $state->upsertAndPrune($body['user'], $body['mode'], $body['client_id'], $body['addresses'], $ttl);

        $oppositeMode = $body['mode'] === 'sensor' ? 'server' : 'sensor';
        $peers = $state->activePeers($oppositeMode, $ttl);

        Logger::get()->info('register_ok', ['user' => $body['user'], 'mode' => $body['mode'], 'client_id' => $body['client_id']]);
        Http::jsonResponse(200, ['peers' => $peers]);
    }
}
