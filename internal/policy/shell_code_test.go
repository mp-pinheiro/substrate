package policy

import (
	"strings"
	"testing"
)

func TestInlineCodeFollowsValues(t *testing.T) {
	flags := map[string]string{"python": "python3 -c", "node": "node -e", "ruby": "ruby -e", "perl": "perl -e", "php": "php -r", "awk": "awk", "lua": "lua -e"}
	cases := map[string]Level{}
	for want, table := range map[Level]map[string][]string{
		LevelAllow: {
			"python": {
				"p='.env'; print(open(p).read())\nfor p in ['a.md','b.md']: open(p,'w')",
				"path='.env'; print(open(path).read())\ndef save(path, text): open(path,'w').write(text)",
				"p='.env'; p += '.example'; open(p,'w')",
				"src, p = '.env', 'a'\nsrc, p = p, str(x); open(p,'w')",
				"p='.env'; t=open(p).read()\nwith open('a') as p: pass\nopen(p,'w')",
				"name=Path('.env')\nfor f in files: print(f.name.replace('a','b'))",
				"open('.env', encoding='ascii'); open('.env', errors='xmlcharrefreplace')",
				"archive.open('gen/x','w')",
				"d=tempfile.mkdtemp(); subprocess.run(['git','commit','-m','x'], cwd=d)",
				"subprocess.run('git commit -m x', shell=True, cwd='/tmp/x'); subprocess.run(['rm','.env'], cwd='/tmp/x')",
				"os.chdir('/tmp/x'); subprocess.run(['git','commit','-m','x']); open('.env','w')",
				"run = dict(cwd=d); subprocess.run(['git','commit','-m','x'], **run)",
				"exec(\"x = 1 > 0\"); db.execute('delete from a where b > 3')",
				"shutil.copy('.env','/tmp/x'); subprocess.run(['echo','x > .env'])",
				"a='x'\n" + strings.Repeat("a=a+a\n", 40) + "open(a,'w')",
				"p='README.md'\ndef load(): p='.env'; return open(p).read()\nopen(p,'w').write(load())",
				"class C:\n    path='.env'\n\ndef run():\n    open(path,'w')",
				"p='.env'; t=open(p).read(); [open(p,'w') for p in ['a','b']]",
				"match x:\n    case {'p': p}:\n        open(p,'w')",
				"p='.env'; t=open(p).read(); (p, q) = f(); open(p,'w')",
				"p='.env'; t=open(p).read()\n[p, q] = f()\nopen(p,'w')",
				"x = dict(\n    path='.env'\n)\nopen(path,'w')",
				"os.environ['HOME']=tempfile.mkdtemp(); (Path.home()/'.claude/settings.json').write_text('x')",
				"subprocess.run('echo {} > ~/.claude/settings.json', shell=True, env={**os.environ, 'HOME': d})",
			},
			"node": {
				"const f='.env'; for (const f of ['a','b']) fs.writeFileSync(f,'x')",
				"const f='.env'; ['a'].forEach(f=>fs.writeFileSync(f,'x')); list.map((f, i) => fs.rmSync(f))",
				"const f='.env'; function save(f) { fs.writeFileSync(f,'x') }",
				`const s=x.replace(/"/g,""); console.log("fs.writeFileSync('.env')")`,
				`const m=/(\w+)/.exec('a > .env'); exec('create table x > deploy/x')`,
				"require('child_process').execSync('git commit -m x', {stdio:'inherit', cwd:'/tmp/x'})",
				"const cwd=make(); require('child_process').execFileSync('git', ['commit','-m','x'], {cwd})",
				"require('child_process').execSync('git commit -m x', options)",
				"const p='out.md'; function rd(){const p='.env'; return fs.readFileSync(p,'utf8')}; fs.writeFileSync(p,rd())",
				"{const f='.env'; read(f)} fs.writeFileSync(f,'x')",
				"const $=cheerio.load(h); $('ul > deploy/x')",
			},
			"ruby": {
				`d=Dir.mktmpdir; File.write("#{d}/.env","x")`,
				`f=".env"; files.each { |f| File.write(f, 1) }`,
				"File.write(\"README.md\", <<~MD)\n  Run `rm .env` to reset, then `git commit`.\nMD\n",
				"Dir.chdir dir do\n  system \"git commit -m x\"\nend",
				`Dir.chdir dir; system("git commit -m x")`,
				"puts %q(`rm .env`); raise %(Use `git commit` first) if a",
				"s.gsub /`rm .env`/, \"x\"",
			},
			"perl": {
				`my $d=shift; open(my $f, ">", "$d/.env")`,
				`open(F, ".env") or die "x > y"; $x =~ s/"//g`,
				`open(my $f,"app/.env") or die`,
				`chdir $d or die; system("git commit -m x");`,
				"print <<'EOT';\nUse `git commit` when done.\nEOT\n",
			},
			"awk": {`$1 > 3 {print ".env"}`, `{f=".env"; print > f ".bak"}`},
		},
		LevelBlock: {
			"python": {
				"p='gen/a'; open('b','w'); open(p,'w')",
				"p: str = '.env'\nif p: open(p,'w')",
				"open('.env', encoding='utf8', mode='w')",
				"open('.env','w' if x else 'a')",
				"import pathlib as p; p.Path('.env').write_text('x')",
				"Path('gen').resolve().joinpath('x').unlink()",
				"open(os.path.join(os.getcwd(),'.env'),'w'); x = '''unterminated",
				"os.remove(os.path.abspath('.env'))",
				"import subprocess as sp; sp.run('rm .env', shell=True, cwd='.')",
				"subprocess.run(['git','commit','-m','x'])",
				"subprocess.run('rm .env', shell=True, env={**os.environ, 'X': '1'})",
				"env='.env'; open(env,'w')",
				"old=os.getcwd(); os.chdir('/tmp'); os.chdir(old); open('.env','w')",
				"def f():\n    p='.env'\n    if x:\n        q='a'\n    open(p,'w')",
			},
			"node": {
				"const h=`<ul>${xs.map(x=>`<li>it's ${x}</li>`).join('')}</ul>`; fs.writeFileSync('.env',h)",
				`if (a) /"/.test(b); fs.writeFileSync('.env','x')`,
				"const q=s=>`\"${s.replace(/\"/g,'x')}\"`; fs.writeFileSync('.env',q('a'))",
				"const r=`${a / b} ${c.split('/')[0]}`; fs.writeFileSync('.env',r)",
				`s=s.replace(/"/g,''); fs.writeFileSync('.env',s)`,
				`const u=s.replace(/https?:\/\//,''); fs.writeFileSync('.env',u)`,
				`const u=s.split(/\//); fs.writeFileSync('.env',u)`,
				"const fs=require('fs'), p='.env'; fs.writeFileSync(p,'x')",
				"fs.writeFileSync(path.join(__dirname,'.env'),'x')",
				"const f=require('fs'); f.writeFileSync('.env','x')",
				"await Bun.$`rm .env`",
			},
			"ruby": {
				`s=File.read("a").gsub(/"/,""); File.write(".env",s)`,
				`s.sub(%r{//},""); FileUtils.rm_rf(".env")`,
				"`rm .env`",
				"x = <<~MD\n  It's done\nMD\nFile.write(\".env\", x)",
				"x = a / b; y = a % b; File.write(\".env\", x)",
			},
			"perl": {
				"print <<EOT;\nIt's done\nEOT\nunlink(\".env\");",
				`open my $f, ">", ".env" or die $!`,
				`s/"//g; open(F,">.env")`,
				`$x =~ s#a#b#; print $#ARGV; unlink(".env")`,
				`my $f=".env"; open(my $h,">",$f)`,
			},
			"php": {`$f=fopen(".env","w");`, `$d="gen"; file_put_contents("$d/x","a");`, "$x = <<<EOT\nIt's done\nEOT;\nunlink(\".env\");"},
			"awk": {`{gsub(/"/,""); print > ".env"}`, `{print | "cat > .env"}`, `BEGIN{f=".env"; print 1 > f}`},
			"lua": {"-- don't\nos.remove(\".env\")"},
		},
	} {
		for lang, codes := range table {
			for _, code := range codes {
				cases[flags[lang]+" '"+strings.ReplaceAll(code, "'", `'\''`)+"'"] = want
			}
		}
	}
	cases[`python3 -c "open('$OUT/.env','w')"`] = LevelAllow
	cases[`OUT=gen; python3 -c "open('$OUT/x','w')"`] = LevelBlock
	guardCases(t, "kit 1.x", `{"protected_paths":["gen/**",".env","**/.env"],"ask_paths":["deploy/**"]}`, "1.0.0", cases, sessionPayload, "gen/x", "deploy/x", ".env")
}
