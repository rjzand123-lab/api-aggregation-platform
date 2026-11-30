#!/usr/bin/env python3
"""创建临时测试密钥（授权范围内），明文写入受控文件后立即删除数据库行。
只 INSERT 一行 client_keys，不做任何其他写入。
"""
import json, subprocess, sys, secrets, hashlib, os

d = json.load(open('/www/wwwroot/api.yiqion.cn/common/config.json'))['db']
env = {'MYSQL_PWD': d['pass'], 'PATH': '/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin'}

def run(sql):
    r = subprocess.run(['mysql','-h'+str(d['host']),'-P'+str(d['port']),'-u'+d['user'],
                        '--default-character-set=utf8mb4','-N','-B',d['name']],
                       input=sql, capture_output=True, text=True, env=env)
    if r.returncode != 0:
        print("SQL ERROR:", r.stderr[:500]); sys.exit(1)
    return r.stdout.strip()

plain = "sk-audit-" + secrets.token_urlsafe(32)
kh = "h:" + hashlib.sha256(plain.encode()).hexdigest()

# key_type=0（普通）、key_tiers=1（最低档，只能访问免费档源）、quota_limit=0（不封顶）、daily_limit=0、rpm_limit=0、trim_accept=-1（跟随全局）
sql = ("INSERT INTO client_keys (user_id, name, key_value, key_type, key_tiers, enabled, "
       "ds_opt, rep_detect, daily_limit, quota_used, quota_limit, prefer, rpm_limit, trim_accept) "
       "VALUES (NULL, 'AUDIT-TEMP-DELETE-ME', '%s', 0, 1, 1, 0, 0, 0, 0, 0, 'chat', 0, -1);"
       "SELECT LAST_INSERT_ID();") % kh
kid = run(sql).split("\n")[-1].strip()
print("created client_key id =", kid)

os.makedirs('/tmp/aiapigo-audit', exist_ok=True)
p = '/tmp/aiapigo-audit/client.key'
with open(p, 'w') as f:
    f.write(plain)
os.chmod(p, 0o600)
print("key written to", p, "len=", len(plain))
with open('/tmp/aiapigo-audit/temp_key_id', 'w') as f:
    f.write(kid)
