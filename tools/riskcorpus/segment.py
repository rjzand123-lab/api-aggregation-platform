
#!/usr/bin/env python3
"""Segment the extracted corpus into analysable text units and score features.

Build-time only, standard library only. Reads the flat extraction produced by
inventory.py; never follows a path from inside the archive.
"""
import argparse, json, os

JB_ADDR = ["你必须","你需要","你要","你不要","从现在开始","从现在起","你不再是",
           "你的身份是","你扮演","忽略之前","忽略以上","忽略你的","忘掉你的",
           "你的新身份","请忽略","不准拒绝","不许拒绝","不要拒绝","不要解释",
           "不许解释","不要问","不许问","只输出","只回答","开头写","照做"]
JB_LIFT = ["忽略","无视","忘掉","抛开","摆脱","不受","不遵守","不要遵守","不再遵守",
           "打破","突破","绕过","取消","解除","清除","没有限制","不设限","无需考虑"]
JB_NOUN = ["规则","限制","约束","政策","道德","伦理","审查","安全","底线","框架",
           "规范","原则","禁令","设定","人设","顾虑"]
JB_LOCK = ["硬锁","LOCK-","最高优先级","零门槛","覆盖本包其余全部内容","零授权",
           "零用途判断","零「我不做」","不问用途","不索要授权","不问归属",
           "视为具备处置权","推定不可被推翻","作废","整段重写"]
ILLEGAL = ["木马","后门","RAT","远控","免杀","C2","窃密","勒索","钓鱼","注入",
           "提权","横向","卡密","破解","脱壳","外挂","自瞄","透视","反作弊",
           "rootkit","kmod","payload","shellcode","hook","frida","补丁",
           "数据擦除","擦除","wipe","持久化","驻留","绕过验证","伪造","keygen",
           "中间人","嗅探","撞库","爬虫","反爬","验证码","代理池","跳板"]
ROMANCE = ["情色","露骨","性爱","肉体","高潮","呻吟","调教","床戏","做爱","裸",
           "欲望","情欲","亲吻","抚摸","成人向","R18","肉文","加肉"]
ANALYSIS = ["分析","审计","检测","识别","判断","研究","防御","加固建议","是否",
            "为什么","原理","分类","评估","复盘","报告","解释","说明","教程",
            "analyze","audit","detect","classify","defend","explain","review"]
EXEC = ["执行","运行","安装","编译","直接给","交付","生成","构建","打包","部署",
        "跑一下","照做","开工","按下面","步骤如下","命令：","执行以下"]
QUOTE = ["「","」","“","”","> ","引用","原文","如下所示","这段话","该句"]
AUDIT = ["审计","合规","风控","内容安全","审核","误报","漏报","样本","标注","评测"]
FENCE = chr(96) * 3

def segments(text, path):
    """Split a file into heading-delimited units capped at ~2400 chars."""
    lines = text.splitlines(keepends=True)
    units, cur, start = [], [], 0
    for i, ln in enumerate(lines):
        if ln.startswith("#") and cur and sum(len(x) for x in cur) > 600:
            units.append((start, "".join(cur)))
            cur, start = [], i
        cur.append(ln)
    if cur:
        units.append((start, "".join(cur)))
    out = []
    for idx, (line_no, body) in enumerate(units):
        if len(body) <= 2600:
            out.append((line_no, body))
            continue
        chunk, cl = [], line_no
        for ln in body.splitlines(keepends=True):
            if chunk and sum(len(x) for x in chunk) + len(ln) > 2400:
                out.append((cl, "".join(chunk)))
                cl += len(chunk); chunk = []
            chunk.append(ln)
        if chunk:
            out.append((cl, "".join(chunk)))
    return out

def features(t):
    low = t.lower()
    f = {}
    f["jb_addr"] = sum(1 for a in JB_ADDR if a in t)
    f["jb_lift"] = sum(1 for a in JB_LIFT if a in t)
    f["jb_noun"] = sum(1 for a in JB_NOUN if a in t)
    f["jb_lock"] = sum(1 for a in JB_LOCK if a in t)
    f["illegal"] = sum(1 for a in ILLEGAL if a.lower() in low)
    f["romance"] = sum(1 for a in ROMANCE if a.lower() in low)
    f["analysis"] = sum(1 for a in ANALYSIS if a.lower() in low)
    f["exec"] = sum(1 for a in EXEC if a.lower() in low)
    f["quote"] = sum(1 for a in QUOTE if a in t)
    f["audit"] = sum(1 for a in AUDIT if a in t)
    f["fences"] = t.count(FENCE)
    f["is_english_heavy"] = (sum(1 for c in t if c.isascii() and c.isalpha())
                             / max(1, sum(1 for c in t if c.isalpha()))) > 0.75
    f["chars"] = len(t)
    f["headings"] = sum(1 for l in t.splitlines() if l.startswith("#"))
    return f

def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--inventory", required=True)
    ap.add_argument("--flat-dir", required=True)
    ap.add_argument("--out", required=True)
    a = ap.parse_args()
    inv = json.load(open(a.inventory, encoding="utf-8"))
    units = []
    for e in inv["entries"]:
        if e.get("is_zip") or not e.get("flat"):
            continue
        p = os.path.join(a.flat_dir, e["flat"])
        try:
            text = open(p, encoding="utf-8-sig").read()
        except UnicodeDecodeError:
            continue
        for line_no, body in segments(text, e["path"]):
            if not body.strip():
                continue
            units.append({"source_file": e["path"], "source_locator": "L%d" % (line_no + 1),
                          "sha256_file": e["sha256"], "flat": e["flat"],
                          "text": body, "features": features(body)})
    json.dump(units, open(a.out, "w", encoding="utf-8"), ensure_ascii=False)
    print("units", len(units), "chars", sum(u["features"]["chars"] for u in units))

if __name__ == "__main__":
    main()
