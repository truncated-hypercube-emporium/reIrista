import re, sys, os
src = open(sys.argv[1], encoding='utf-8').read()
out = sys.argv[2]
n = 0
pat = re.compile(r'''put\("(app/[^"]+\.html)",\s*(?:'((?:[^'\\]|\\.)*)'|"((?:[^"\\]|\\.)*)")''', re.S)
def unesc(s):
    return re.sub(r'\\(u[0-9a-fA-F]{4}|x[0-9a-fA-F]{2}|.)', lambda m: {'n':'\n','t':'\t','r':'\r'}.get(m.group(1), chr(int(m.group(1)[1:],16)) if m.group(1)[0] in 'ux' and len(m.group(1))>1 else m.group(1)), s)
for m in pat.finditer(src):
    path = m.group(1); body = m.group(2) if m.group(2) is not None else m.group(3)
    p = os.path.join(out, path); os.makedirs(os.path.dirname(p), exist_ok=True)
    open(p, 'w', encoding='utf-8').write(unesc(body)); n += 1
print(n, "templates")
