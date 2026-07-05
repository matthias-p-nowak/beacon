<?php

require_once __DIR__ . '/Http.php';
require_once __DIR__ . '/Router.php';
require_once __DIR__ . '/Config.php';
require_once __DIR__ . '/Logger.php';
require_once __DIR__ . '/Auth.php';
require_once __DIR__ . '/State.php';
require_once __DIR__ . '/handlers/StunHandler.php';
require_once __DIR__ . '/handlers/RegisterHandler.php';

$configFile = __DIR__ . '/data/config.json';
$stateFile = __DIR__ . '/data/state.json';
$logDir = __DIR__ . '/data/logs';

try {
    $config = Config::load($configFile);
} catch (Throwable $e) {
    // The app-level Logger can't be configured without a readable config, so
    // fall back to PHP's own error log, pointed at a known file, to avoid
    // losing this entirely or depending on the SAPI's default destination.
    if (!is_dir($logDir)) {
        @mkdir($logDir, 0755, true);
    }
    ini_set('error_log', $logDir . '/bootstrap-errors.log');
    error_log('beacon rendezvous bootstrap failure: ' . $e->getMessage());
    Http::errorResponse(500, 'internal_error, loading config failed');
    exit;
}

date_default_timezone_set((string) $config->get('timezone', 'UTC'));

$logging = $config->get('logging', []);
Logger::init(
    $logDir,
    (bool) ($logging['enabled'] ?? true),
    (int) ($logging['max_files'] ?? 5)
);
