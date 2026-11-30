#!/usr/bin/env python3
"""A 组：绕过网关直连上游，二分探测真实输入能力。

修正点（相对第一版）：
- max_tokens 设 64（16 太小，思考型模型会 finish_reason=length 且 content 为空）
- 成功判据 = HTTP2xx + 无错误信封 + prompt_tokens>0（**不再**要求 content 非空）
- content 为空只记为空回复观测项，不作为容量失败依据
"""
import json, os, time, urllib.request, urllib.error

OUT = "/tmp/aiapigo-audit/results_A.jsonl"

def synth(n_tokens):
    # 用可预测的英文填充；实测该源约 1.95 字符/token（见下方 prompt_tokens 回填）
    word = "lorem ipsum dolor sit amet consectetur adipiscing elit sed do eiusmod tempor "
    approx_chars_per_token = 2.0
    target_chars = int(n_tokens * approx_chars_per_token)
    reps = max(1, target_chars // len(word))
    return word * reps

def call(base_url, key, model, text, max_tokens=64, timeout=300):
    body = {"model": model,
            "messages": [{"role":"system","content":"Reply with exactly: OK"},
                         {"role":"user","content":text}],
            "max_tokens": max_tokens, "stream": False, "temperature": 0}
    req = urllib.request.Request(base_url, data=json.dumps(body).encode(), method="POST",
        headers={"Content-Type":"application/json","Authorization":"Bearer "+key})
    rec = {"base_url":base_url,"model":model,"in_chars":len(text),"max_tokens":max_tokens}
    t0 = time.time()
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            raw = r.read(); rec["http"]=r.status
            try: j=json.loads(raw)
            except Exception:
                rec["verdict"]="BAD_JSON"; rec["error"]=raw[:200].decode("utf-8","replace"); return rec
            u=j.get("usage") or {}
            rec["prompt_tokens"]=u.get("prompt_tokens"); rec["completion_tokens"]=u.get("completion_tokens")
            ch=j.get("choices") or []
            rec["finish_reason"]=ch[0].get("finish_reason") if ch else None
            c=""
            if ch and isinstance(ch[0].get("message"),dict): c=ch[0]["message"].get("content") or ""
            rec["content_head"]=c[:40]; rec["content_empty"]= (c.strip()=="")
            if isinstance(j.get("error"),dict):
                rec["verdict"]="UPSTREAM_ERROR_ENVELOPE"
                rec["error"]=json.dumps(j["error"],ensure_ascii=False)[:300]
            elif not rec.get("prompt_tokens"):
                rec["verdict"]="ZERO_USAGE"
            else:
                rec["verdict"]="OK"
    except urllib.error.HTTPError as e:
        rec["http"]=e.code; rec["error"]=e.read()[:400].decode("utf-8","replace")
        rec["verdict"]="HTTP_%d"%e.code
    except Exception as e:
        rec["http"]=0; rec["error"]=repr(e)[:300]; rec["verdict"]="EXCEPTION"
    rec["elapsed"]=round(time.time()-t0,2)
    return rec

def log(rec):
    with open(OUT,"a") as f: f.write(json.dumps(rec,ensure_ascii=False)+"\n")
    print(json.dumps({k:rec.get(k) for k in ("model","in_chars","http","prompt_tokens","verdict","elapsed","finish_reason","content_empty","error")},ensure_ascii=False))

HARD_STOP = {"HTTP_429","HTTP_401","HTTP_403","HTTP_402","HTTP_402","EXCEPTION"}

def probe(url,key,model,label,start=16000,cap=1400000,max_steps=10):
    lo=0; hi=None; cur=start; steps=0; last=None
    while steps<max_steps:
        steps+=1
        text=synth(cur)
        rec=call(url,key,model,text); rec["label"]=label; rec["target_tokens"]=cur; log(rec); last=rec
        if rec["verdict"]=="OK":
            lo=rec["prompt_tokens"]
            if hi is None:
                if cur>=cap: break
                cur=min(cur*2,cap); continue
            nxt=(lo+hi)//2
            if hi-nxt<2000: break
            cur=nxt; continue
        if rec["verdict"] in HARD_STOP:
            return {"label":label,"model":model,"max_ok_prompt_tokens":lo,"stopped":rec["verdict"],"steps":steps}
        hi=cur
        if lo==0:
            cur=max(cur//2,2000); continue
        nxt=(lo+hi)//2
        if hi-nxt<2000: break
        cur=nxt
    return {"label":label,"model":model,"max_ok_prompt_tokens":lo,"first_fail_target":hi,"steps":steps,"last":last}

targets=[(2,"https://api.deepseek.com/v1/chat/completions","deepseek-flash","源2 DeepSeek官方"),
         (3,"https://integrate.api.nvidia.com/v1/chat/completions","z-ai/glm-5.3-flash","源3 NVIDIA NIM"),
         (9,"https://token.sensenova.cn/v1/chat/completions","sensenova-6.8-flash-lite","源9 日日新")]
summary=[]
for sid,url,model,label in targets:
    kp="/tmp/aiapigo-audit/src%d.key"%sid
    if not os.path.exists(kp): print("SKIP",label); continue
    key=open(kp).read().strip()
    print("\n===== A: 直连 %s / %s ====="%(label,model))
    r=probe(url,key,model,label); summary.append(r)
    print("  →",json.dumps(r,ensure_ascii=False)); time.sleep(2)
print("\n===== A 汇总 =====")
print(json.dumps(summary,ensure_ascii=False,indent=1))
