<?php

declare(strict_types=1);

namespace Fileservice;

/**
 * 网关返回非 2xx 时抛出。
 */
class ApiException extends \RuntimeException
{
    /** @var int HTTP 状态码 */
    public int $status;

    public function __construct(int $status, string $message)
    {
        parent::__construct($message, $status);
        $this->status = $status;
    }
}
