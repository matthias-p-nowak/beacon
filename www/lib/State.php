<?php

final class State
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
        if (!file_exists($path)) {
            file_put_contents($path, json_encode(['entries' => []]));
        }
        $raw = file_get_contents($path);
        $data = json_decode($raw, true);
        if (!is_array($data) || !isset($data['entries'])) {
            $data = ['entries' => []];
        }
        return new self($path, $data);
    }

    /**
     * Upserts the (user, mode, client_id) entry and prunes entries older
     * than the TTL, all under one exclusive lock so GC never races a
     * concurrent registration. $addresses is the caller's full list of
     * candidate addresses (local LAN + public), used to work around NAT
     * hairpinning -- see docs/design.md's "NAT hairpinning" section.
     */
    public function upsertAndPrune(string $user, string $mode, string $clientId, array $addresses, int $ttlSeconds): void
    {
        $fh = fopen($this->path, 'c+');
        if ($fh === false) {
            throw new RuntimeException('cannot_open_state');
        }
        try {
            flock($fh, LOCK_EX);
            $raw = stream_get_contents($fh);
            $data = json_decode($raw, true);
            if (!is_array($data) || !isset($data['entries'])) {
                $data = ['entries' => []];
            }

            $now = (int) round(microtime(true) * 1000);
            $cutoff = $now - $ttlSeconds * 1000;

            $entries = array_values(array_filter(
                $data['entries'],
                fn($e) => ($e['last_seen'] ?? 0) >= $cutoff
            ));

            $found = false;
            foreach ($entries as &$entry) {
                if ($entry['user'] === $user && $entry['mode'] === $mode && $entry['client_id'] === $clientId) {
                    $entry['addresses'] = $addresses;
                    $entry['last_seen'] = $now;
                    $found = true;
                    break;
                }
            }
            unset($entry);

            if (!$found) {
                $entries[] = [
                    'user' => $user,
                    'mode' => $mode,
                    'client_id' => $clientId,
                    'addresses' => $addresses,
                    'last_seen' => $now,
                ];
            }

            $data['entries'] = $entries;

            ftruncate($fh, 0);
            rewind($fh);
            fwrite($fh, json_encode($data, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES));
            fflush($fh);
            $this->data = $data;
        } finally {
            flock($fh, LOCK_UN);
            fclose($fh);
        }
    }

    public function activePeers(string $mode, int $ttlSeconds): array
    {
        $now = (int) round(microtime(true) * 1000);
        $cutoff = $now - $ttlSeconds * 1000;

        $out = [];
        foreach ($this->data['entries'] as $entry) {
            if ($entry['mode'] === $mode && ($entry['last_seen'] ?? 0) >= $cutoff) {
                $out[] = [
                    'user' => $entry['user'],
                    'client_id' => $entry['client_id'],
                    'addresses' => $entry['addresses'],
                ];
            }
        }
        return $out;
    }
}
