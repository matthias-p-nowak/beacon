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

$config = Config::load($configFile);

date_default_timezone_set((string) $config->get('timezone', 'UTC'));

$logging = $config->get('logging', []);
Logger::init(
    $logDir,
    (bool) ($logging['enabled'] ?? true),
    (int) ($logging['max_files'] ?? 5)
);
