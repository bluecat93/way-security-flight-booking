# End-to-end API smoke test against the running stack (Temporal + worker + server).
# Start the worker and the server with the test payment codes on, and the
# server with a short hold so the expiry check finishes quickly:
#   $env:PAYMENT_TEST_CODES='true'; go run ./cmd/worker
#   $env:PAYMENT_TEST_CODES='true'; $env:HOLD_DURATION='30s'; go run ./cmd/server
# Then run:  pwsh scripts/smoke-test.ps1      (PowerShell 7+)
$ErrorActionPreference = 'Stop'
$base = 'http://localhost:8080/api'
$fails = 0
function Call($method, $path, $body) {
  $p = @{ Method = $method; Uri = "$base$path"; SkipHttpErrorCheck = $true; ContentType = 'application/json' }
  if ($body) { $p.Body = ($body | ConvertTo-Json -Compress) }
  $r = Invoke-WebRequest @p
  [pscustomobject]@{ Status = [int]$r.StatusCode; Body = ($r.Content | ConvertFrom-Json -AsHashtable); Raw = $r.Content; Time = $r.Headers['X-Server-Time'] }
}
function Check($name, $cond, $info) { if ($cond) { "PASS  $name" } else { "FAIL  $name  -> $info"; $script:fails++ } }
function WaitStatus($id, $want, $secs) {
  $deadline = (Get-Date).AddSeconds($secs)
  do { $o = (Call GET "/orders/$id").Body; if ($want -contains $o.status) { return $o }; Start-Sleep -Milliseconds 500 } while ((Get-Date) -lt $deadline)
  return $o
}
function SeatStatus($flight, $seat) { ((Call GET "/flights/$flight/seats").Body.seats | Where-Object { $_.seatId -eq $seat }).status }

# Health / flights
$r = Call GET '/health'; Check 'health 200 + X-Server-Time' ($r.Status -eq 200 -and $r.Time) $r.Raw
Check 'test payment codes on (PAYMENT_TEST_CODES=true)' ($r.Body.testPaymentCodes -eq $true) $r.Raw
$r = Call GET '/flights'; Check 'flights: 3' ($r.Status -eq 200 -and $r.Body.Count -eq 3) $r.Raw
$r = Call GET '/flights/FB303/seats'; Check 'seat map 60 seats, no orderId leak' ($r.Status -eq 200 -and $r.Body.seats.Count -eq 60 -and $r.Raw -notmatch 'orderId') $r.Raw.Substring(0,80)

# Pick seats that are free right now (earlier runs may have booked some)
$free = ((Call GET '/flights/FB303/seats').Body.seats | Where-Object status -eq 'available' | Select-Object -ExpandProperty seatId)
$s1, $s2, $s3, $s4 = $free[0], $free[1], $free[2], $free[3]

# Order A holds s1,s2
$a = (Call POST '/orders' @{ flightId = 'FB303' }); Check 'create order 201 CREATED' ($a.Status -eq 201 -and $a.Body.status -eq 'CREATED' -and $a.Body.holdExpiresAt) $a.Raw
$A = $a.Body.orderId
$r = Call PUT "/orders/$A/seats" @{ seats = @($s1, $s2) }; Check "A holds $s1,$s2" ($r.Status -eq 200 -and $r.Body.status -eq 'SEATS_HELD') $r.Raw
Check "$s1 shows held" ((SeatStatus FB303 $s1) -eq 'held') ''

# Order B conflicts on s1
$B = (Call POST '/orders' @{ flightId = 'FB303' }).Body.orderId
$r = Call PUT "/orders/$B/seats" @{ seats = @($s1, $s3) }
Check "B conflict on $s1 -> 409 SEAT_UNAVAILABLE with details" ($r.Status -eq 409 -and $r.Body.error.code -eq 'SEAT_UNAVAILABLE' -and $r.Body.error.details.seats -contains $s1) $r.Raw
Check "$s3 NOT grabbed by B (all-or-nothing)" ((SeatStatus FB303 $s3) -eq 'available') ''
$r = Call PUT "/orders/$B/seats" @{ seats = @('99Z') }; Check 'invalid seat -> 400 INVALID_SEAT' ($r.Status -eq 400 -and $r.Body.error.code -eq 'INVALID_SEAT') $r.Raw

# Race: 5 orders grab s4 at the same time; exactly one wins
$ids = 1..5 | ForEach-Object { (Call POST '/orders' @{ flightId = 'FB303' }).Body.orderId }
$results = $ids | ForEach-Object -Parallel {
  (Invoke-WebRequest -Method PUT -Uri "http://localhost:8080/api/orders/$_/seats" -Body (@{ seats = @($using:s4) } | ConvertTo-Json) -ContentType 'application/json' -SkipHttpErrorCheck).StatusCode
} -ThrottleLimit 5
Check "race for ${s4}: exactly one 200, four 409" ((($results | Where-Object { $_ -eq 200 }).Count -eq 1) -and (($results | Where-Object { $_ -eq 409 }).Count -eq 4)) ($results -join ',')

# Payment validation
$r = Call POST "/orders/$A/payment" @{ code = '12a45' }; Check 'bad code -> 400 INVALID_PAYMENT_CODE' ($r.Status -eq 400 -and $r.Body.error.code -eq 'INVALID_PAYMENT_CODE') $r.Raw
$r = Call POST "/orders/$B/payment" @{ code = '12345' }; Check 'pay with no seats -> 409 INVALID_STATE' ($r.Status -eq 409 -and $r.Body.error.code -eq 'INVALID_STATE') $r.Raw

# A pays with 11111 -> CONFIRMED, seats booked
$r = Call POST "/orders/$A/payment" @{ code = '11111' }; Check 'pay -> 202 PAYMENT_PENDING, timer stopped' ($r.Status -eq 202 -and $r.Body.status -eq 'PAYMENT_PENDING' -and $null -eq $r.Body.holdExpiresAt) $r.Raw
$o = WaitStatus $A @('CONFIRMED') 15
Check 'A CONFIRMED with FB- code' ($o.status -eq 'CONFIRMED' -and $o.confirmationCode -match '^FB-[0-9A-F]{6}$') ($o | ConvertTo-Json -Compress)
Start-Sleep -Milliseconds 500
Check "$s1 booked" ((SeatStatus FB303 $s1) -eq 'booked') ''
$r = Call PUT "/orders/$A/seats" @{ seats = @($s3) }; Check 'change seats after confirm -> 409 INVALID_STATE' ($r.Status -eq 409 -and $r.Body.error.code -eq 'INVALID_STATE') $r.Raw

# C pays with 00000 -> 3 attempts fail -> order FAILED, seat released, no more payment
$C = (Call POST '/orders' @{ flightId = 'FB303' }).Body.orderId
Call PUT "/orders/$C/seats" @{ seats = @($s3) } | Out-Null
Call POST "/orders/$C/payment" @{ code = '00000' } | Out-Null
$o = WaitStatus $C @('FAILED','CONFIRMED') 20
Check 'C FAILED after 3 failed attempts, with a reason' ($o.status -eq 'FAILED' -and $o.payment.attempts -eq 3 -and $o.failureReason -match 'Payment failed after 3 attempts' -and $null -eq $o.holdExpiresAt) ($o | ConvertTo-Json -Compress)
Start-Sleep -Milliseconds 500
Check "$s3 released after failed payment" ((SeatStatus FB303 $s3) -eq 'available') ''
$r = Call POST "/orders/$C/payment" @{ code = '11111' }; Check 'pay a FAILED order -> 409 INVALID_STATE' ($r.Status -eq 409 -and $r.Body.error.code -eq 'INVALID_STATE') $r.Raw
$s3 = ((Call GET '/flights/FB303/seats').Body.seats | Where-Object status -eq 'available' | Select-Object -First 1).seatId

# Normal code: should mostly succeed (15% x3 failure ~ 0.3%)
$D = (Call POST '/orders' @{ flightId = 'FB303' }).Body.orderId
Call PUT "/orders/$D/seats" @{ seats = @($s3) } | Out-Null
Call POST "/orders/$D/payment" @{ code = '54321' } | Out-Null
$o = WaitStatus $D @('CONFIRMED','SEATS_HELD') 20
Check 'D normal code CONFIRMED' ($o.status -eq 'CONFIRMED') ($o | ConvertTo-Json -Compress)

# Expiry: B holds a seat, wait for the 30s hold to run out
$free2 = ((Call GET '/flights/FB303/seats').Body.seats | Where-Object status -eq 'available' | Select-Object -First 1).seatId
$E = (Call POST '/orders' @{ flightId = 'FB303' }).Body.orderId
Call PUT "/orders/$E/seats" @{ seats = @($free2) } | Out-Null
$o = WaitStatus $E @('EXPIRED') 40
Check 'E EXPIRED after 30s' ($o.status -eq 'EXPIRED' -and $o.failureReason -match '30 seconds') ($o | ConvertTo-Json -Compress)
Start-Sleep -Milliseconds 500
Check "$free2 released after expiry" ((SeatStatus FB303 $free2) -eq 'available') ''

$r = Call GET '/orders/does-not-exist'; Check 'unknown order -> 404' ($r.Status -eq 404 -and $r.Body.error.code -eq 'ORDER_NOT_FOUND') $r.Raw
"`n$fails failure(s)"
