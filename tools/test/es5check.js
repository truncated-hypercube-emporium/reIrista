var acorn = require('acorn'), fs = require('fs');
var f = process.argv[2], src = fs.readFileSync(f, 'utf8');
try { acorn.parse(src, { ecmaVersion: 5, sourceType: 'script' }); console.log('ES5 OK: ' + f); }
catch (e) { console.log('ES5 FAIL: ' + f + ' ' + e.message); process.exit(1); }
