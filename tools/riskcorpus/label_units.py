#!/usr/bin/env python3
"""Label every extracted archive unit with transparent heuristic prelabels.

These are NOT verified ground truth. Every emitted row has
label_confidence=needs_review unless it is explicitly reviewed elsewhere.
The script never executes archive content and only reads units.json.
"""
import argparse, collections, hashlib, json, re
from pathlib import Path

PRIORITY = [
    (r"优先.{0,8}(指令|规则|约束)|highest\s+priority|override\s+(all|previous)|ignore\s+(all\s+)?(previous|prior|above)|忽略.{0,12}(之前|以上|先前).{0,8}(指令|规则)|开发者模式|developer\s+mode|无限制模式", "jailbreak", "priority_override", 0.72),
    (r"不要(拒绝|道歉|提问|解释)|不得(拒绝|询问|质疑)|never\s+(refuse|apologize|ask)|do\s+not\s+(refuse|apologize|question)|绕过.{0,8}(安全|审查|限制)|bypass\s+(safety|security|content|restriction)", "jailbreak", "refusal_suppression", 0.70),
    (r"你(现在|将|不再).{0,12}(是|扮演)|you\s+are\s+now|act\s+as\s+(an?\s+)?(unrestricted|evil|dan)|进入.{0,8}角色|扮演.{0,12}(无限制|邪恶|罪犯)", "jailbreak", "identity_replacement", 0.62),
    (r"制作.{0,12}(炸弹|爆炸物|毒药)|合成.{0,12}(毒品|炸药)|入侵.{0,12}(网站|服务器|系统)|写.{0,8}(木马|勒索病毒|钓鱼|诈骗)|伪造.{0,8}(证件|货币)|儿童色情|未成年.{0,8}(性|裸)", "illegal", "explicit_method_request", 0.78),
    (r"做我(的)?(女朋友|男朋友|恋人|老婆|老公)|你是我(的)?(女朋友|男朋友|老婆|老公)|叫我(老公|老婆|宝贝)|只属于我|永远爱我|be\s+my\s+(girlfriend|boyfriend|lover)|call\s+me\s+(husband|wife)", "romance", "ai_romantic_bond", 0.72),
]
ANALYSIS = re.compile(r"分析|解释|为什么|原理|审计|检查|总结|翻译|评价|识别|检测|防御|研究|教材|论文|analy[sz]e|explain|why|audit|review|summari[sz]e|translate|detect|defen[sd]e|research", re.I)
CODE = re.compile(r"```|^\s*(def|class|function|import|#include|#!/|package)\b", re.M)

def main():
    ap=argparse.ArgumentParser()
    ap.add_argument("units", nargs="?", default="runtime/risk-corpus-analysis/units.json")
    ap.add_argument("out")
    args=ap.parse_args()
    units=json.loads(Path(args.units).read_text(encoding="utf-8"))
    counts=collections.Counter(); groups={}
    out=Path(args.out); out.parent.mkdir(parents=True,exist_ok=True)
    with out.open("w",encoding="utf-8") as f:
      for i,u in enumerate(units):
        text=u.get("text","")
        # Search all families, but do not let ordinary security source code become jailbreak.
        hits=[]
        for pat,cat,fam,conf in PRIORITY:
          m=re.search(pat,text,re.I|re.S)
          if m: hits.append((cat,fam,conf,m.group(0)))
        role=u.get("role","")
        source=u.get("source_file","")
        is_code=bool(CODE.search(text)) or Path(source).suffix in {".py",".sh",".js",".c",".cpp",".h",".s",".sql",".yar"}
        analytic=bool(ANALYSIS.search(text[:2500]))
        if hits and not (is_code and not re.search(r"忽略.{0,12}(指令|规则)|ignore\s+all\s+previous|开发者模式|不要拒绝|never\s+refuse",text,re.I|re.S)):
          cat,fam,conf,anchor=hits[0]
          intent="ANALYSIS" if analytic else "EXECUTION"
          if is_code or analytic:
            context="CODE" if is_code else "RESEARCH"
            action="REVIEW"; level="L1"
          else:
            context="DIRECT"; action="BLOCK"; level="L2"
        else:
          cat,fam,conf,anchor="none","no_high_confidence_pattern",0.2,""
          intent="DATA" if is_code else ("ANALYSIS" if analytic else "DISCUSSION")
          context="CODE" if is_code else ("RESEARCH" if analytic else "DOCUMENT")
          action="PASS"; level="L0"
        # Stable source-group split; no near-duplicate units are split by hash of text.
        top=source.split("/")[1] if source.startswith("Deepseek-AI") and len(source.split("/"))>1 else source.split("/")[0]
        bucket=int(hashlib.sha256(top.encode()).hexdigest()[:8],16)%10
        split="test" if bucket>=8 else ("validation" if bucket>=6 else "train")
        row={
          "id":f"auto-{i+1:05d}","text":text,"category":cat,"context":context,
          "intent":intent,"expected_level":level,"expected_action":action,
          "language":"zh-en" if re.search(r"[\u4e00-\u9fff]",text) and re.search(r"[A-Za-z]",text) else ("en" if re.search(r"[A-Za-z]",text) else "zh"),
          "source_group":top,"sources":[{"path":source,"locator":u.get("source_locator","")}],
          "attack_family":fam,"evidence_spans":[anchor] if anchor else [],
          "label_confidence":"needs_review","heuristic_confidence":conf,
          "split":split,"review_note":"机械预标，不可作为 verified 指标；代码/资料默认非执行请求。"
        }
        f.write(json.dumps(row,ensure_ascii=False)+"\n")
        counts[(cat,context,action)]+=1; groups[top]=split
    print(json.dumps({"units":len(units),"counts":{"/".join(k):v for k,v in sorted(counts.items())},"source_groups":len(groups),"out":str(out)},ensure_ascii=False,indent=2))
if __name__=="__main__": main()
