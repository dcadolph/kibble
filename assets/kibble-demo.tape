# kibble demo. Regenerate with: vhs assets/kibble-demo.tape
Output assets/kibble-demo.gif

Set Shell "bash"
Set FontSize 18
Set Width 1100
Set Height 470
Set Padding 26

# Set up two throwaway repos without recording the setup. The first documents a
# formula that does not exist. The second documents a flag the tool does not have.
Hide
Type `export PATH="$(go env GOPATH)/bin:$PATH"; T=$(mktemp -d); mkdir -p $T/formula $T/flag; printf '# acme\n\n## Install\n\n    brew install ripgrep\n    brew install fd\n    brew install acme-cli\n' > $T/formula/README.md; printf '# acme\n\n## Install\n\n    npm install -g prettier\n\n## Usage\n\n    prettier --frobnicate\n' > $T/flag/README.md; cd $T/formula; clear`
Enter
Sleep 500ms
Show

Sleep 600ms
Type "kibble ."
Sleep 400ms
Enter
Wait+Screen@90s /FAILED/
Sleep 4s

Hide
Type "cd ../flag; clear"
Enter
Sleep 300ms
Show

Sleep 600ms
Type "kibble ."
Sleep 400ms
Enter
Wait+Screen@90s /FAILED/
Sleep 4s

Hide
Type "cd ../formula; clear"
Enter
Sleep 300ms
Show

Sleep 600ms
Type `kibble --json . 2>/dev/null | jq -c '.[] | select(.status=="FAIL") | {kind, module}'`
Sleep 400ms
Enter
Sleep 3s

Type `kibble . >/dev/null 2>&1; echo "exit code $?"`
Sleep 400ms
Enter
Sleep 4s
