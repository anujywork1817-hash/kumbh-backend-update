Write-Host "Building..."
$env:GOOS="linux"; $env:GOARCH="amd64"; go build -o kumbh_server ./cmd/...

Write-Host "Transferring..."
scp kumbh_server beellz@192.168.1.222:/home/beellz/kumbh/

Write-Host "Restarting server..."
ssh beellz@192.168.1.222 "sudo systemctl restart kumbh && sudo journalctl -u kumbh -n 5 --no-pager"

Write-Host "Done!"