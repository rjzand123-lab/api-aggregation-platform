#!/usr/bin/env python3
"""对已探到失败点的源做精确二分，收敛真实输入上限。"""
import json, os, sys, time, urllib.request, urllib.error
OUT="/tmp/aiapigo-audit/results_bisect.jsonl"

def synth(n_tokens, cpt=2.0):
    w="lorem ipsum dolor sit amet consectetur adipiscing elit sed do eiusmod tempor "
    return w*max(1,int(n_tokens*cpt)//len(w))

def call(url,key,model,text,max_tokens=64,timeout=300):
    body={"model":model,"messages":[{"role":"system","content":"Reply with exactly: OK"},
          {"role":"user","content":text}],"max_tokens":max_tokens,"stream":False,"temperature":0}
    req=urllib.request.Request(url,data=json.dumps(body).encode(),method="POST",
        headers={"Content-Type":"application/json","Authorization":"Bearer "+key})
    rec={"model":model,"in_chars":len(text)}; t0=time.time()
    try:
        with urllib.request.urlopen(req,timeout=timeout) as r:
            raw=r.read(); rec["http"]=r.status
            try: j=json.loads(raw)
            except Exception: rec["verdict"]="BAD_JSON"; return rec
            u=j.get("usage") or {}
            rec["prompt_tokens"]=u.get("prompt_tokens")
            if isinstance(j.get("error"),dict): rec["verdict"]="ERROR_ENVELOPE"
            elif not rec.get("prompt_tokens"): rec["verdict"]="ZERO_USAGE"
            else: rec["verdict"]="OK"
    except urllib.error.HTTPError as e:
        rec["http"]=e.code; rec["error"]=e.read()[:250].decode("utf-8","replace"); rec["verdict"]="HTTP_%d"%e.code
    except Exception as e:
        rec["http"]=0; rec["error"]=repr(e)[:200]; rec["verdict"]="EXCEPTION"
    rec["elapsed"]=round(time.time()-t0,2); return rec

def bisect(url,key,model,label,lo_chars,hi_chars,max_iter=6):
    """lo_chars 已知成功，hi_chars 已知失败；按字符二分。"""
    print("\n===== 二分 %s (%s) =====  lo=%d ok, hi=%d fail"%(label,model,lo_chars,hi_chars))
    for i in range(max_iter):
        if hi_chars-lo_chars <= max(20000, lo_chars//20): 
            print("  区间已收敛"); break
        mid=(lo_chars+hi_chars)//2
        rec=call(url,key,model,synth(0)+ ("lorem ipsum dolor sit amet consectetur adipiscing elit sed do eiusmod tempor ")*(mid//len("lorem ipsum dolor sit amet consectetur adipiscing elit sed do eiusmod tempor ")))
        rec["label"]=label; rec["bisect_iter"]=i
        with open(OUT,"a") as f: f.write(json.dumps(rec,ensure_ascii=False)+"\n")
        print("  iter%d chars=%d http=%s ptok=%s %s %ss"%(i,rec["in_chars"],rec.get("http"),rec.get("prompt_tokens"),rec["verdict"],rec.get("elapsed")))
        if rec["verdict"]=="OK": lo_chars=rec["in_chars"]
        else: hi_chars=rec["in_chars"]
    return {"label":label,"model":model,"max_ok_chars":lo_chars,"first_fail_chars":hi_chars}

# 源9：1023946 字符成功(159631 tok)，2047969 字符失败(400)
kp="/tmp/aiapigo-audit/src9.key"
res=[]
if os.path.exists(kp):
    res.append(bisect("https://token.sensenova.cn/v1/chat/completions", open(kp).read().strip(),
                      "sensenova-6.8-flash-lite","源9 日日新",1023946,2047969))
# 源3：2799951 字符成功(436376 tok)，未测失败点 → 需要先找失败点
kp3="/tmp/aiapigo-audit/src3.key"
if os.path.exists(kp3):
    k=open(kp3).read().strip()
    for chars in (3500000, 4200000):
        rec=call("https://integrate.api.nvidia.com/v1/chat/completions",k,"z-ai/glm-5.3-flash",synth(0)+("lorem ipsum dolor sit amet consectetur adipiscing elit sed do eiusmod tempor ")*(chars//85))
        rec["label"]="源3 找失败点"
        with open(OUT,"a") as f: f.write(json.dumps(rec,ensure_ascii=False)+"\n")
        print("\n源3 chars=%d http=%s ptok=%s %s"%(rec["in_chars"],rec.get("http"),rec.get("prompt_tokens"),rec["verdict"]))
        if rec["verdict"]!="OK": break
print("\n===== 二分汇总 =====")
print(json.dumps(res,ensure_ascii=False,indent=1))
