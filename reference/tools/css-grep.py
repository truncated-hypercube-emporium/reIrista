import re,sys
css=open(sys.argv[1],encoding='utf-8').read()
css=re.sub(r'/\*.*?\*/','',css,flags=re.S)
# flatten: capture media context
out=[]; pos=0; media=''
tok=re.compile(r'(@media[^{]+)\{|([^{}]+)\{([^{}]*)\}|\}')
for m in tok.finditer(css):
    if m.group(1): media=m.group(1).strip()
    elif m.group(2) is not None: out.append((media,m.group(2).strip(),m.group(3).strip()))
    else: media=''
pats=sys.argv[2:]
for med,sel,body in out:
    if any(re.search(p,sel) for p in pats):
        print(('['+med+'] ' if med else '')+sel+' {'+body+'}')
