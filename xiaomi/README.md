# Xiaomi Cloud / MIoT Client

A small, dependency-free Go client for the Xiaomi Cloud API.

The `xiaomi` package is device-type agnostic. It handles:

- passToken authentication
- service-token exchange
- region detection
- signed cloud requests
- device, home, and room discovery
- generic MIoT property batches

Device-specific packages live under `xiaomi/<device>`. For example,
`xiaomi/heater` knows the `zhimi.heater.mc2a` model and its properties.

## Layout

```text
miheatermonitor/
  xiaomi/
    README.md
    client.go
    config.go
    crypto.go
    devices.go
    properties.go
    types.go
    heater/
      heater.go
  cmd/
    xiaomi/
      main.go
```

`xiaomi/heater` imports `xiaomi`. The dependency never goes the other way.

## Quick start

```go
client := xiaomi.NewClient(xiaomi.Config{
    PassToken: passToken,
    UserID:    userID,
})

if err := client.Authenticate(ctx); err != nil {
    return err
}

devices, err := client.ListDevices(ctx)
if err != nil {
    return err
}

heaters := heater.Filter(devices)
states, err := heater.ReadStates(
    ctx,
    client,
    heater.DIDs(heaters),
    heater.DefaultProps,
)
```

The CLI uses a two-field `auth.json`:

```json
{
  "pass_token": "...",
  "user_id": "..."
}
```

`auth.json` is password-equivalent. It is git-ignored, mode 0600, and never
committed.

## How Xiaomi Cloud authentication works

### 1. serviceLogin

```http
GET https://account.xiaomi.com/pass/serviceLogin?sid=xiaomiio&_json=true
Cookie: sdkVersion=3.8.6; deviceId=...; userId=...; passToken=...
User-Agent: Android-7.1.1-... APP/xiaomi.smarthome APPV/62830
```

The response body starts with `&&&START&&&` and contains:

```text
code
userId
cUserId
ssecurity
location
nonce
```

`location` points at the security token service. Its query contains the data
center:

```text
https://sts.api.io.mi.com/sts?...&p_idc=Europe&p_ur=SI
```

`p_idc` is mapped to the API host:

| `p_idc` | Region | API host |
|---|---|---|
| China | `cn` | `api.io.mi.com` |
| Europe | `de` | `de.api.io.mi.com` |
| India | `i2` | `i2.api.io.mi.com` |
| Russia | `ru` | `ru.api.io.mi.com` |
| Singapore | `sg` | `sg.api.io.mi.com` |
| Taiwan | `tw` | `tw.api.io.mi.com` |
| United States | `us` | `us.api.io.mi.com` |

Only the Europe mapping is verified against the current account. Unknown
values leave the region unset and produce an explicit error. There is no
manual region override.

### 2. Security token service

GET the `location` with the session cookies. The response sets a
`serviceToken` cookie.

If no token is returned, retry with:

```text
clientSign = base64(sha1("nonce=<nonce>&<ssecurity>"))
```

appended as a query parameter.

### 3. Signed cloud requests

Every cloud API call is a form POST to:

```text
https://<api-host>/app/<api>
```

Body fields:

```text
data           compact JSON payload
rc4_hash__     sha1_sign("POST", url, [data], signedNonce)
data           RC4-encrypted
rc4_hash__     RC4-encrypted
signature      sha1_sign("POST", url, [data, rc4_hash__], signedNonce)
ssecurity
_nonce
```

Signing helpers:

- `nonce`: random 8 bytes + current minute number, base64
- `signedNonce`: base64(sha256(decode(ssecurity) + decode(nonce)))
- `sha1_sign`: SHA-1 over `METHOD&path&key=value...&signedNonce`
- RC4 key: base64-decoded signed nonce
- RC4 discards the first 1024 bytes
- encrypted values are base64

API cookies:

```text
userId, serviceToken, yetAnotherServiceToken,
locale, timezone, is_daylight, dst_offset, channel=MI_APP_STORE
```

Response handling:

- HTTP 401 / code `3` / `auth err` → authentication error
- if the response does not contain `"message"`, decrypt it with the request nonce
- parse `{code, message, result}`
- non-zero code → API error

The client retries once after a fresh passToken login on an auth error.

## Authentication errors and token refresh

`serviceToken` is a short-lived runtime token. The client refreshes it
automatically when an API call reports an authentication error, then retries
the request once. Callers do not need to refresh on a schedule.

The passToken is the long-lived credential. When Xiaomi rejects it, the client
returns an error that matches:

```go
errors.Is(err, xiaomi.ErrReauthRequired)
```

This means the passToken/user_id pair must be replaced. The caller should
report it to the user and obtain new values. After receiving new values, swap
them in place:

```go
client.SetCredentials(passToken, userID)
```

`SetCredentials` clears the old service token and reauth state, so the next
request logs in with the new passToken.

Other errors:

- `xiaomi.AuthError` — authentication failed; check `ErrReauthRequired` first.
- `xiaomi.NetworkError` — transient transport failure; retry later.
- `xiaomi.APIError` — Xiaomi accepted the request but returned a non-zero API
  code.

## Device discovery

The client combines three endpoints:

1. `home/device_list` (legacy, best effort)
2. `v2/homeroom/gethome_merged`
3. `v2/home/home_device_list` per home, with pagination

Results are merged by `did`. `home_name` and `room_name` are attached from
`homelist[].roomlist[].dids`.

## Reading properties

Generic reads use:

```http
POST /app/device/batchdevicedatas
```

Payload:

```json
[
  {
    "did": "650284190",
    "props": ["prop.2.1", "prop.2.5", "prop.4.7"]
  }
]
```

The response values are strings or null:

```json
{
  "650284190": {
    "prop.2.1": "true",
    "prop.2.5": "19.0",
    "prop.4.7": "18.72"
  }
}
```

This endpoint preserves decimals. `miotspec/prop/get` and
`v2/miotspec/prop/get` round the same heater temperature to an integer, so
they must not be the primary source for decimal values.

A null value means the device did not report that property (often offline).
Do not interpret null as `false` or `0`.

## Writing properties

Writes use `miotspec/prop/set` with numeric service/property IDs, not the
`prop.<siid>.<piid>` string keys used for reads:

```http
POST /app/miotspec/prop/set
```

Payload:

```json
{
  "params": [
    {"did": "650284190", "siid": 2, "piid": 5, "value": 21.0}
  ]
}
```

The response is an acknowledgement array; entries may omit `code`:

```json
{
  "code": 0,
  "message": "ok",
  "result": [
    {"did": "650284190", "siid": 2, "piid": 5, "code": 0}
  ]
}
```

Go API:

```go
type PropSet struct {
    DID   string
    SIID  int
    PIID  int
    Value any
}

results, err := client.SetProps(ctx, []xiaomi.PropSet{
    {DID: did, SIID: 2, PIID: 5, Value: 21.0},
})
```

A non-zero code inside `result` becomes `*xiaomi.PropError`. An empty `result`
is not treated as an error because some firmware acknowledges writes without
returning items, so callers should read the property back when confirmation
matters.

## Heater package

`xiaomi/heater` contains:

```go
const Model = "zhimi.heater.mc2a"

const (
    PropIsOn
    PropFault
    PropTargetTemperature
    PropCountdownTime
    PropCurrentTemperature
    PropPhysicalControlsLocked
    PropAlarm
    PropIndicatorLightOn
    PropButtonPressed // notify only
    PropHwEnable
    PropUseTime
    PropCountryCode
    PropManufacturer
    PropModel
    PropSerialNumber
    PropFirmwareRevision
    PropSerialNo
)

var DefaultProps = []string{
    PropIsOn,
    PropTargetTemperature,
    PropCurrentTemperature,
}
```

`DefaultProps` is the standard monitor set. Other constants are defined but
are not requested by default.

`ReadStates` takes the property list explicitly:

```go
states, err := heater.ReadStates(ctx, client, dids, heater.DefaultProps)
```

A heater is `Available=false` when `prop.2.1` is null.

Only `is_on`, `target_temperature`, and `current_temperature` are decoded into
`State` fields. Extra properties passed to `ReadStates` are still available in
`State.Raw`.

Write helpers mirror the readable properties:

```go
heater.TurnOn(ctx, client, did)
heater.TurnOff(ctx, client, did)
heater.SetTargetTemperature(ctx, client, did, 21)

power, target := true, 22.0
heater.Write(ctx, client, did, &power, &target) // one cloud call
```

`SetTargetTemperature` rejects values outside `heater.MinTargetTemperature`
(18 °C) and `heater.MaxTargetTemperature` (28 °C). The MIoT spec advertises a
1 °C step, but the float value is sent as-is so fractional targets can be
tested against the device.

## Adding support for another device

1. Find the device in `ListDevices`. Note its `Model` and `SpecType` (the MIoT URN).

2. Fetch the MIoT spec:

   ```text
   GET https://miot-spec.org/miot-spec-v2/instance?type=<spec_type>
   ```

   Fallbacks and browsing:

   - `https://spec.miot-spec.com/miot-spec-v2/instance?type=<spec_type>`
   - `https://home.miot-spec.com/spec/<model>`

3. Inspect the spec:

   ```json
   {
     "services": [
       {
         "iid": 2,
         "type": "urn:miot-spec-v2:service:...",
         "properties": [
           {
             "iid": 1,
             "type": "urn:miot-spec-v2:property:on:...",
             "format": "bool",
             "access": ["read", "write", "notify"],
             "value-range": null
           }
         ]
       }
     ]
   }
   ```

   The property key is always:

   ```text
   prop.<service.iid>.<property.iid>
   ```

4. Verify the property with the real device:

   ```json
   [{"did": "<did>", "props": ["prop.<siid>.<piid>"]}]
   ```

   Use `device/batchdevicedatas` through `Client.ReadBatch`.

5. Check precision and null behavior from the raw strings. Do not trust
   `value-range` alone: the heater spec says step 1 for its environment
   temperature, but the cloud returns values like `18.72`.

6. Create a package:

   ```text
   xiaomi/<device-type>/
     <device-type>.go
     <device-type>_test.go
   ```

   Include:

   - `Model`
   - property constants
   - `DefaultProps`
   - `State`
   - `ReadStates`
   - `Filter` / `DIDs`

   `ReadStates` should pass the requested props to
   `client.ReadBatch`.

7. Add tests using raw batch maps. Cover:

   - normal values
   - decimal strings
   - bool strings
   - null/offline values
   - invalid numbers

8. If the device type should appear in the CLI, update `cmd/xiaomi`.

## References

Protocol references:

- [`al-one/hass-xiaomi-miot`](https://github.com/al-one/hass-xiaomi-miot)  
  Python reference for login, STS, RC4, and device calls.
  Relevant files: `custom_components/xiaomi_miot/core/xiaomi_cloud.py` and
  `core/utils.py`.

- [`Squachen/micloud`](https://github.com/Squachen/micloud)  
  Python reference for nonce generation, signed nonces, request signatures,
  and RC4 behavior. This package is not imported by the Go client.

Related protocol references:

- [`XiaoMi/ha_xiaomi_home`](https://github.com/XiaoMi/ha_xiaomi_home) — official
  Home Assistant integration; API and MIoT spec behavior.
- [`miot-spec.org`](https://miot-spec.org/) — MIoT spec API.
- [`home.miot-spec.com`](https://home.miot-spec.com/) — model/spec browser.

## Security

- `passToken` is equivalent to the Xiaomi account password.
- Never log credentials, raw cookies, `ssecurity`, or `serviceToken`.
- Do not commit `auth.json`.
- The client is read-only.
- Use context-aware HTTP requests with timeouts.
