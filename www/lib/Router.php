<?php

final class Router
{
    public static function resolvePath(): string
    {
        if (!empty($_SERVER['PATH_INFO'])) {
            return self::normalize($_SERVER['PATH_INFO']);
        }

        $uri = parse_url($_SERVER['REQUEST_URI'] ?? '/', PHP_URL_PATH) ?: '/';
        $scriptDir = rtrim(str_replace('\\', '/', dirname($_SERVER['SCRIPT_NAME'] ?? '')), '/');
        if ($scriptDir !== '' && str_starts_with($uri, $scriptDir)) {
            $uri = substr($uri, strlen($scriptDir));
        }
        $uri = '/' . ltrim($uri, '/');

        if ($uri !== '/' && $uri !== '/index.php') {
            return self::normalize($uri);
        }

        if (!empty($_GET['r'])) {
            return self::normalize((string) $_GET['r']);
        }

        return '/';
    }

    private static function normalize(string $path): string
    {
        $path = '/' . trim($path, '/');
        return $path === '//' ? '/' : (rtrim($path, '/') ?: '/');
    }
}
