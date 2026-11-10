<?php
/**
 * 反代源账号展示串
 *
 * 职责：从反代源首把启用密钥的凭据 JSON 里提取「能认人、但不泄露完整凭据」的短标签，
 * 供后台「反代渠道」列表的「账号」列展示（admin/relay.html）。
 *
 * 安全：只输出 uid/项目号的前几位、API Key 前 4 位、profileArn 末 6 位，
 * 绝不回显 accessToken / refreshToken / 完整 API Key。
 *
 * 关联：common/relay.php（协议注册表）、api/admin-routes/relay-sources.php（调用方）、
 *       api/admin-routes/source-list.php（密钥解密方式一致）。
 */
declare(strict_types=1);

/**
 * 按协议提取账号展示串。
 *
 * @param string $protocol       反代协议 id（relay_protocols() 的键）
 * @param string $credentialJson 已解密的凭据原文（可能为裸 Key，如 iFlow）
 * @return string 可直接展示的短标签；无法识别时为「—」
 */
function relay_account_label(string $protocol, string $credentialJson): string
{
    $raw = trim($credentialJson);
    $data = json_decode($raw, true);
    if (!is_array($data)) {
        // iFlow 允许直接填裸 API Key（见 common/relay.php 的 credential 提示），
        // 这类凭据不是 JSON，按 Key 前缀展示而不是误报「格式异常」。
        if ($protocol === 'iflow' && $raw !== '' && $raw[0] !== '{') {
            return substr($raw, 0, 4) . '***';
        }
        return '凭据格式异常';
    }

    /** 取标量字段并转成去空白的字符串；缺失/非标量一律空串 */
    $str = static function (string $key) use ($data): string {
        $v = $data[$key] ?? null;
        return is_scalar($v) ? trim((string)$v) : '';
    };

    switch ($protocol) {
        case 'workbuddy':
            // 例：2bf0d2fc… · www.workbuddy.ai
            $uid = $str('uid');
            $domain = $str('domain');
            $parts = [];
            if ($uid !== '') {
                $parts[] = substr($uid, 0, 8) . '…';
            }
            if ($domain !== '') {
                $parts[] = $domain;
            }
            return $parts ? implode(' · ', $parts) : '—';

        case 'qoder':
        case 'qwen-code':
            $uid = $str('uid');
            return $uid === '' ? '—' : substr($uid, 0, 8);

        case 'kiro':
            // 例：us-east-1 · …a1b2c3（profileArn 末 6 位足以区分账号）
            $region = $str('region');
            $arn = $str('profileArn');
            $parts = [];
            if ($region !== '') {
                $parts[] = $region;
            }
            if ($arn !== '') {
                $parts[] = '…' . substr($arn, -6);
            }
            return $parts ? implode(' · ', $parts) : '—';

        case 'iflow':
            $key = $str('apiKey');
            return $key === '' ? '—' : substr($key, 0, 4) . '***';

        case 'gemini-cli':
            $project = $str('project_id');
            return $project === '' ? '—' : substr($project, 0, 12);

        case 'trae':
            // 例：张三 · UID uid-778…（账号名 + userId 前 8 位）
            $name = $str('username');
            $uid = $str('userId');
            $parts = [];
            if ($name !== '') {
                $parts[] = $name;
            }
            if ($uid !== '') {
                $parts[] = 'UID ' . substr($uid, 0, 8);
            }
            return $parts ? implode(' · ', $parts) : '—';

        default:
            return '—';
    }
}
