<?php

final class Auth
{
    public static function authenticate(Config $config, string $username, string $password): array
    {
        if ($username === '' || $password === '') {
            return ['ok' => false, 'status' => 400, 'error' => 'missing_credentials'];
        }

        $user = $config->findUser($username);
        if ($user === null) {
            return ['ok' => false, 'status' => 401, 'error' => 'unknown_user'];
        }

        $storedHash = $user['password'] ?? '';
        if ($storedHash === '') {
            // Trust-on-first-use: the first submitted password becomes the stored hash.
            $config->setUserPasswordIfUnset($username, password_hash($password, PASSWORD_DEFAULT));
            return ['ok' => true, 'status' => 200, 'error' => null];
        }

        if (!password_verify($password, $storedHash)) {
            return ['ok' => false, 'status' => 401, 'error' => 'bad_password'];
        }

        return ['ok' => true, 'status' => 200, 'error' => null];
    }
}
