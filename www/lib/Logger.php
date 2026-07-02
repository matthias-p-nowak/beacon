<?php

final class Logger
{
    private static ?Logger $instance = null;

    private string $dir;
    private bool $enabled;
    private int $maxFiles;

    private function __construct(string $dir, bool $enabled, int $maxFiles)
    {
        $this->dir = $dir;
        $this->enabled = $enabled;
        $this->maxFiles = $maxFiles;
        if ($this->enabled && !is_dir($this->dir)) {
            mkdir($this->dir, 0755, true);
        }
    }

    public static function init(string $dir, bool $enabled, int $maxFiles): void
    {
        self::$instance = new self($dir, $enabled, $maxFiles);
    }

    public static function get(): self
    {
        if (self::$instance === null) {
            self::$instance = new self(sys_get_temp_dir(), false, 5);
        }
        return self::$instance;
    }

    public function info(string $message, array $context = []): void
    {
        $this->log('info', $message, $context);
    }

    public function warn(string $message, array $context = []): void
    {
        $this->log('warn', $message, $context);
    }

    public function error(string $message, array $context = []): void
    {
        $this->log('error', $message, $context);
    }

    private function log(string $level, string $message, array $context): void
    {
        if (!$this->enabled) {
            return;
        }

        $line = json_encode([
            'ts_ms' => (int) round(microtime(true) * 1000),
            'level' => $level,
            'message' => $message,
            'context' => $context,
        ], JSON_UNESCAPED_SLASHES) . "\n";

        $fh = @fopen($this->currentFile(), 'a');
        if ($fh !== false) {
            flock($fh, LOCK_EX);
            fwrite($fh, $line);
            flock($fh, LOCK_UN);
            fclose($fh);
        }

        $this->trimOldFiles();
    }

    private function currentFile(): string
    {
        return $this->dir . '/rendezvous-' . date('Y-m-d-H') . '.log';
    }

    private function trimOldFiles(): void
    {
        $files = glob($this->dir . '/rendezvous-*.log');
        if ($files === false || count($files) <= $this->maxFiles) {
            return;
        }
        sort($files);
        $toDelete = array_slice($files, 0, count($files) - $this->maxFiles);
        foreach ($toDelete as $file) {
            @unlink($file);
        }
    }
}
