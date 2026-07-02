<?php

final class Http
{
    public static function jsonBody(): array
    {
        $raw = file_get_contents('php://input');
        $data = json_decode($raw, true);
        if (!is_array($data) || json_last_error() !== JSON_ERROR_NONE) {
            self::errorResponse(400, 'invalid_json');
            exit;
        }
        return $data;
    }

    public static function jsonResponse(int $status, array $body): void
    {
        http_response_code($status);
        header('Content-Type: application/json; charset=utf-8');
        echo json_encode($body, JSON_UNESCAPED_SLASHES);
    }

    public static function errorResponse(int $status, string $code): void
    {
        self::jsonResponse($status, ['error' => $code]);
    }
}
