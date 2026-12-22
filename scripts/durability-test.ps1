# Durability test: kill the Temporal worker in the middle of an order, start it
# again, and check the order still finishes correctly. This is what Temporal
# gives us: the order's state and timers live in the Temporal server, not in
# the worker process, so a crashed worker just picks up where it left off.
#
# Needs: Temporal dev server + the REST server started with the test settings
#   cd backend; .\bin\server.exe -config config.test.json
# and NO other worker running (this script starts and kills its own, also with
# -config config.test.json: 20-second hold, test payment codes on).
# Build the worker first:  cd backend; go build -o bin\worker.exe ./cmd/worker
# Run:  pwsh scripts/durability-test.ps1
$ErrorActionPreference = 'Stop'
$base = 'http://localhost:8080/api'
$workerExe = Join-Path $PSScriptRoot '..\backend\bin\worker.exe'
# Absolute path, because the worker is started from wherever this script runs.
$testConfig = (Resolve-Path (Join-Path $PSScriptRoot '..\backend\config.test.json')).Path
$fails = 0

function Check($name, $ok, $info = '') {
    if ($ok) { Write-Host "PASS  $name" -ForegroundColor Green }
    else { Write-Host "FAIL  $name  $info" -ForegroundColor Red; $script:fails++ }
}
function Api($method, $path, $body) {
    $p = @{ Method = $method; Uri = "$base$path"; ContentType = 'application/json'; SkipHttpErrorCheck = $true }
    if ($body) { $p.Body = ($body | ConvertTo-Json) }
    Invoke-RestMethod @p
}
function Start-Worker { Start-Process -FilePath $workerExe -ArgumentList '-config', "`"$testConfig`"" -WindowStyle Hidden -PassThru }
function FreeSeat($flight) {
    ((Api GET "/flights/$flight/seats").seats | Where-Object status -eq 'available' | Select-Object -Last 1).seatId
}
function WaitStatus($id, $status, $seconds) {
    $deadline = (Get-Date).AddSeconds($seconds)
    while ((Get-Date) -lt $deadline) {
        $o = Api GET "/orders/$id"
        if ($o.status -eq $status) { return $o }
        Start-Sleep -Milliseconds 500
    }
    return Api GET "/orders/$id"
}

$worker = Start-Worker
Start-Sleep 2

# --- 1. Worker dies while seats are held: the 20 s hold still expires. ---
Write-Host "`n[1] Kill the worker during a seat hold"
$seat = FreeSeat 'FB101'
$o = Api POST '/orders' @{ flightId = 'FB101' }
$null = Api PUT "/orders/$($o.orderId)/seats" @{ seats = @($seat) }
Check 'seat held' ((Api GET "/orders/$($o.orderId)").status -eq 'SEATS_HELD')

Stop-Process -Id $worker.Id -Force
Write-Host "      worker killed; waiting 25 s (longer than the 20 s hold)..."
Start-Sleep 25
# With no worker, nothing can answer the order's query, so the API can't read
# the order at all: it waits ~10 s and returns an error (README, Known limitations).
$mid = Invoke-RestMethod -Uri "$base/orders/$($o.orderId)" -SkipHttpErrorCheck -StatusCodeVariable midStatus -TimeoutSec 30
Write-Host "      while the worker is down, reading the order returns HTTP $midStatus $($mid.error.code) (expected: orders can't be read without a worker)"
Check 'reading the order fails (5xx) while no worker runs' ($midStatus -ge 500) "HTTP $midStatus"

$worker = Start-Worker
Write-Host "      worker restarted"
$after = WaitStatus $o.orderId 'EXPIRED' 15
Check 'order expired after restart' ($after.status -eq 'EXPIRED') $after.status
$seatNow = ((Api GET '/flights/FB101/seats').seats | Where-Object seatId -eq $seat).status
Check "seat $seat released" ($seatNow -eq 'available') $seatNow

# --- 2. Worker dies during payment: the attempt times out, retries continue. ---
Write-Host "`n[2] Kill the worker during payment (code 99999: every attempt times out)"
$seat = FreeSeat 'FB202'
$o = Api POST '/orders' @{ flightId = 'FB202' }
$null = Api PUT "/orders/$($o.orderId)/seats" @{ seats = @($seat) }
$null = Api POST "/orders/$($o.orderId)/payment" @{ code = '99999' }
Start-Sleep 2
Stop-Process -Id $worker.Id -Force
Write-Host "      worker killed during attempt 1; restarting in 5 s..."
Start-Sleep 5
$worker = Start-Worker
$after = WaitStatus $o.orderId 'FAILED' 60
Check 'payment finished with 3 attempts, order FAILED' ($after.status -eq 'FAILED' -and $after.payment.attempts -eq 3) "$($after.status) attempts=$($after.payment.attempts)"

# --- 3. Worker dies during payment that would succeed. ---
Write-Host "`n[3] Kill the worker right after paying with 11111"
$seat = FreeSeat 'FB303'
$o = Api POST '/orders' @{ flightId = 'FB303' }
$null = Api PUT "/orders/$($o.orderId)/seats" @{ seats = @($seat) }
$null = Api POST "/orders/$($o.orderId)/payment" @{ code = '11111' }
Stop-Process -Id $worker.Id -Force
Write-Host "      worker killed; restarting in 5 s..."
Start-Sleep 5
$worker = Start-Worker
$after = WaitStatus $o.orderId 'CONFIRMED' 30
Check 'order confirmed after restart' ($after.status -eq 'CONFIRMED') $after.status
$seatNow = ((Api GET '/flights/FB303/seats').seats | Where-Object seatId -eq $seat).status
Check "seat $seat booked" ($seatNow -eq 'booked') $seatNow

Stop-Process -Id $worker.Id -Force
Write-Host ''
if ($fails -eq 0) { Write-Host 'ALL DURABILITY CHECKS PASSED' -ForegroundColor Green } else { Write-Host "$fails CHECK(S) FAILED" -ForegroundColor Red; exit 1 }
