# API

Scripts, CI and tools such as Terraform can manage an organization over HTTP with an API key. An API key is not for connecting
to networks: a server gets a [server key](client.md#servers) for that.

## Create a key

In the panel open **API keys**, choose what the key may change and how many days it works, at most 365. The key is shown once.

| May change | What it can do |
|---|---|
| **Only read** | Read everything in the organization, also its logs. All other keys can do this too |
| **Networks, rules, devices, routes, names** | Also give people access to networks, create server keys, add routers |
| **Members and groups** | Add and remove ordinary members, manage groups. Networks and rules may be tied to a group, so this can give access as well |
| **Networks, members and groups** | Both |

No key can appoint or remove admins and owners, create other API keys, or see other organizations and the platform. A key belongs to
the organization: it goes on working when the person who created it leaves. The **Log** shows what a key did under its name.

## Where the API is

At the address of the admin panel, which is [not open to the internet](server.md). A script on another computer reaches it as you
do: through SSH, or [over the VPN](server.md#the-admin-panel-over-the-vpn) from a server that is connected with a server key
and has a rule for the server `sitka-admin`.

```sh
export SITKA=http://localhost:8421 KEY=ska_...
api() { curl -fsS -X "$1" "$SITKA/v1$2" -H "Authorization: Bearer $KEY" -H 'Content-Type: application/json' ${3:+-d "$3"}; }

ORG=$(api GET /api-key | jq -r .organization.id)
NET=$(api POST "/organizations/$ORG/networks" '{"name":"office","cidr":"10.7.0.0/24"}' | jq -r .id)
GROUP=$(api POST "/organizations/$ORG/groups" '{"name":"developers"}' | jq -r .id)
api PUT "/organizations/$ORG/network-groups/$NET/$GROUP"
api POST "/organizations/$ORG/rules" "{\"network_id\":\"$NET\",\"from\":{\"kind\":\"group\",\"id\":\"$GROUP\"},\"to\":{\"kind\":\"everything\"},\"protocol\":\"tcp\",\"ports\":\"22,443\"}"
```

## Reference

[openapi.json](openapi.json) describes every request and answer in the OpenAPI 3.1 format. Your own server gives the same for its
version at `/v1/openapi.json`; many tools can show it or make a client from it.

- Lists come whole, without pages, except **connections**, which has the latest 200 and more with `?before=ID`, and
  **audit**, which has the latest 200.
- An error has a status and `{"error": "..."}`: 400 wrong input, 401 wrong or expired key, 403 the key may not do this, 404 no
  such object, 409 a conflict, such as a name that exists.
- Adding a member to a group and similar `PUT` requests can be repeated without harm. A repeated `POST` gives 409, or a second object if
  its name does not have to be unique.

## What stays the same

Within `/v1` fields and requests can be added, but those in the description are not removed or renamed and keep their
meaning. So ignore fields that you do not know. Requests that are not in the description belong to the panel and can change at any
time, as can the local API of the daemon.
