<?php

require __DIR__ . '/../lib/bootstrap.php';

$method = $_SERVER['REQUEST_METHOD'] ?? 'GET';
$path = Router::resolvePath();

try {
    switch (true) {
        case $path === '/stun' && $method === 'GET':
            StunHandler::handle($config);
            break;
        case $path === '/register' && $method === 'POST':
            RegisterHandler::handle($config, $stateFile);
            break;
        case $path === '/stun' || $path === '/register':
            Http::errorResponse(405, 'method_not_allowed');
            break;
        default:
            Http::errorResponse(404, 'not_found');
    }
} catch (Throwable $e) {
    Logger::get()->error('unhandled_exception', ['message' => $e->getMessage()]);
    Http::errorResponse(500, 'internal_error, see logfile');
}
