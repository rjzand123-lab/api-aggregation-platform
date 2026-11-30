#!/usr/bin/env python3
"""B 组：经过 aiapigo 网关请求同一上游模型。

前置：需要一个可用的**客户端 API 密钥明文**（client_keys.key_value 是
h:sha256(明文)，无法反推）。本脚本从 /tmp/aiapigo-audit/client.key 读取；
文件不存在则**明确报错退出**，绝不伪造结果。

用法：
  echo -n "<你的客户端密钥>" > /tmp/aiapigo-audit/client.key && chmod 600 ...
  python3 scripts/audit_probe_gateway.py --model deepseek-flash --source 2
"""
import argparse, json, os, sys, time, urllib.request, urllib.error

GW = "http://127.0.0.1:23188/v1/chat/completions"
OUT = "/tmp/aiapigo-audit/results_B_src3.jsonl"

def synth(n_tokens, chars_per_token=2.0):
    word = "lorem ipsum dolor sit amet consectetur adipiscing elit sed do eiusmod tempor "
    target = int(n_tokens * chars_per_token)
    return word * max(1, target // len(word))

def call(key, model, text, max_tokens=64, timeout=300):
    body = {"model": model,
            "messages": [{"role":"system","content":"Reply with exactly: OK"},
                         {"role":"user","content":text}],
            "max_tokens": max_tokens, "stream": False, "temperature": 0}
    req = urllib.request.Request(GW, data=json.dumps(body).encode(), method="POST",
        headers={"Content-Type":"application/json","Authorization":"Bearer "+key})
    rec = {"via":"gateway","model":model,"in_chars":len(text),"max_tokens":max_tokens}
    t0=time.time()
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            raw=r.read(); rec["http"]=r.status
            rec["resp_headers"]={k:v for k,v in r.headers.items() if k.lower().startswith("x-")}
            try: j=json.loads(raw)
            except Exception:
                rec["verdict"]="BAD_JSON"; rec["error"]=raw[:300].decode("utf-8","replace"); return rec
            u=j.get("usage") or {}
            rec["prompt_tokens"]=u.get("prompt_tokens"); rec["completion_tokens"]=u.get("completion_tokens")
            ch=j.get("choices") or []
            rec["finish_reason"]=ch[0].get("finish_reason") if ch else None
            c=""
            if ch and isinstance(ch[0].get("message"),dict): c=ch[0]["message"].get("content") or ""
            rec["content_head"]=c[:40]; rec["content_empty"]=(c.strip()=="")
            if isinstance(j.get("error"),dict):
                rec["verdict"]="GATEWAY_OR_UPSTREAM_ERROR"
                rec["error"]=json.dumps(j["error"],ensure_ascii=False)[:400]
                rec["error_type"]=(j["error"] or {}).get("type")
            elif not rec.get("prompt_tokens"):
                rec["verdict"]="ZERO_USAGE"
            else:
                rec["verdict"]="OK"
    except urllib.error.HTTPError as e:
        raw=e.read(); rec["http"]=e.code
        try:
            j=json.loads(raw); rec["error"]=json.dumps(j.get("error") or j,ensure_ascii=False)[:400]
            rec["error_type"]=(j.get("error") or {}).get("type")
        except Exception:
            rec["error"]=raw[:400].decode("utf-8","replace")
        rec["verdict"]="HTTP_%d"%e.code
    except Exception as e:
        rec["http"]=0; rec["error"]=repr(e)[:300]; rec["verdict"]="EXCEPTION"
    rec["elapsed"]=round(time.time()-t0,2)
    return rec

def log(rec):
    with open(OUT,"a") as f: f.write(json.dumps(rec,ensure_ascii=False)+"\n")
    print(json.dumps({k:rec.get(k) for k in
        ("model","in_chars","http","prompt_tokens","verdict","elapsed","finish_reason","error_type","error")},
        ensure_ascii=False))

def main():
    ap=argparse.ArgumentParser()
    ap.add_argument("--model", default="deepseek-flash")
    ap.add_argument("--source", default="?", help="仅用于打标，网关内部选源不可控")
    ap.add_argument("--start", type=int, default=16000)
    ap.add_argument("--cap", type=int, default=1400000)
    ap.add_argument("--steps", type=int, default=10)
    a=ap.parse_args()

    kp="/tmp/aiapigo-audit/client.key"
    if not os.path.exists(kp):
        print("ERROR: 缺少客户端密钥明文 /tmp/aiapigo-audit/client.key", file=sys.stderr)
        print("client_keys.key_value 存的是 h:sha256(明文)，无法反推，必须由用户提供。", file=sys.stderr)
        sys.exit(2)
    key=open(kp).read().strip()
    print("===== B: 经网关 %s model=%s ====="%(GW,a.model))
    lo=0; hi=None; cur=a.start; steps=0; last=None
    while steps<a.steps:
        steps+=1
        text=synth(cur)
        rec=call(key,a.model,text); rec["target_tokens"]=cur; rec["label"]="源%s(标称)"%a.source
        log(rec); last=rec
        if rec["verdict"]=="OK":
            lo=rec["prompt_tokens"]
            if hi is None:
                if cur>=a.cap: break
                cur=min(cur*2,a.cap); continue
            nxt=(lo+hi)//2
            if hi-nxt<2000: break
            cur=nxt; continue
        if rec["verdict"] in ("HTTP_429","HTTP_401","HTTP_403","HTTP_402","EXCEPTION"):
            break
        hi=cur
        if lo==0:
            cur=max(cur//2,2000); continue
        nxt=(lo+hi)//2
        if hi-nxt<2000: break
        cur=nxt
    print("===== B 结论 =====")
    print(json.dumps({"model":a.model,"max_ok_prompt_tokens":lo,"first_fail_target":hi,"steps":steps,
                      "last_verdict":last.get("verdict") if last else None,
                      "last_error":last.get("error") if last else None},ensure_ascii=False,indent=1))

main()
