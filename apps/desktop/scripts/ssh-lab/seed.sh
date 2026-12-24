#!/bin/sh
# A Project with the file kinds, Git states and commands the checks need.
set -eu
cd "$HOME"
git config --global user.name 'Lab User'
git config --global user.email lab@example.invalid
git config --global init.defaultBranch main
git init -q --bare origin.git
git init -q demo
cd demo
mkdir -p src docs '中文 目录' .agents/skills/lab-skill
echo '# Demo on the SSH host' > README.md
printf 'export const add = (a, b) => a - b; // bug: subtracts\n' > src/math.js
printf 'const http = require("http");\nconst port = 4173;\nhttp.createServer((_, res) => res.end("hello from the SSH host")).listen(port, "127.0.0.1", () => console.log("http://localhost:" + port));\n' > src/server.js
printf '{"name":"demo","scripts":{"dev":"node src/server.js","test":"echo tests passed","fail":"exit 3"}}\n' > package.json
echo '你好，远程主机' > '中文 目录/说明 文件.md'
printf -- '---\nname: lab-skill\ndescription: Skill that exists only on the SSH host\n---\nReply with LAB-SKILL.\n' > .agents/skills/lab-skill/SKILL.md
printf 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==' | base64 -d > docs/pixel.png
head -c 65536 /dev/urandom > docs/binary.bin
i=0; while [ $i -lt 20000 ]; do echo "line $i of a long file"; i=$((i+1)); done > docs/long.txt
ln -s ../README.md docs/link.md
git add -A
git commit -qm 'Initial commit'
git remote add origin "$HOME/origin.git"
git push -qu origin main
git checkout -qb feature/remote
echo 'feature' > src/feature.js
git add -A
git commit -qm 'Add feature'
git push -qu origin feature/remote
git checkout -q main
echo 'uncommitted change' >> README.md
echo 'untracked' > untracked.txt
