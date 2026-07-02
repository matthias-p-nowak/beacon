<?php

final class Config
{
    private string $path;
    private array $data;

    private function __construct(string $path, array $data)
    {
        $this->path = $path;
        $this->data = $data;
    }

    public static function load(string $path): self
    {
        $raw = @file_get_contents($path);
        if ($raw === false) {
            throw new RuntimeException("cannot_read_config: $path");
        }
        $data = json_decode($raw, true);
        if (!is_array($data)) {
            throw new RuntimeException("invalid_config_json: $path");
        }
        return new self($path, $data);
    }

    public function get(string $key, $default = null)
    {
        return $this->data[$key] ?? $default;
    }

    public function findUser(string $username): ?array
    {
        foreach ($this->data['users'] ?? [] as $user) {
            if (($user['username'] ?? null) === $username) {
                return $user;
            }
        }
        return null;
    }

    /**
     * Sets a user's password hash, but only if the stored password is
     * currently empty (trust-on-first-use) -- never clobbers an existing hash.
     * Re-reads the file under an exclusive lock to avoid a lost-update race
     * between two concurrent first-time logins for the same user.
     */
    public function setUserPasswordIfUnset(string $username, string $hash): void
    {
        $fh = fopen($this->path, 'c+');
        if ($fh === false) {
            throw new RuntimeException('cannot_open_config');
        }
        try {
            flock($fh, LOCK_EX);
            $raw = stream_get_contents($fh);
            $fresh = json_decode($raw, true);
            if (!is_array($fresh)) {
                $fresh = $this->data;
            }
            foreach ($fresh['users'] as &$user) {
                if (($user['username'] ?? null) === $username) {
                    if (($user['password'] ?? '') === '') {
                        $user['password'] = $hash;
                    }
                    break;
                }
            }
            unset($user);

            ftruncate($fh, 0);
            rewind($fh);
            fwrite($fh, json_encode($fresh, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES));
            fflush($fh);
            $this->data = $fresh;
        } finally {
            flock($fh, LOCK_UN);
            fclose($fh);
        }
    }
}
