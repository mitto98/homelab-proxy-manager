# Access Lists

An Access List restricts who may reach a **Proxy Host**. It can allow only certain
networks, ask for a username and password, or both. You create lists under **Access
Lists** in the sidebar and choose one in a Proxy Host's **Access List** field. One list
can be shared by many hosts. (Redirection Hosts cannot have an Access List.)

![The Access Lists page](../images/access-lists.png)

![Editing an Access List](../images/access-list-edit.png)


## A list has

| Part | Meaning |
|---|---|
| Name | unique ignoring case, at most 64 characters |
| Networks | allowed client addresses: CIDR ranges or single addresses, IPv4 or IPv6 (`192.168.0.0/16`, `203.0.113.7`, `2001:db8::/32`). At most 200 per list |
| Users | username and password pairs for basic authentication. At most 100 per list |

- **Networks only allow.** There is no way to block an address: requests from outside the
  listed networks get `403`. Leave Networks empty to allow every address.
- **Users**: visitors are asked for a username and password by the browser (HTTP basic
  authentication); without or with a wrong one they get `401`. Leave Users empty to ask
  for no password. A username is 1 to 64 characters and has no colon. A password has at
  least 12 characters (at most 72 bytes) and is stored as a bcrypt hash; it is never shown
  again.
- **Both together**: a visitor must come from an allowed network **and** give a valid
  login. There is no "either one" mode in version 1.
- **An empty list** (no networks, no users) restricts nothing. The page says "no
  restriction active".

When you edit a list, the users and networks you leave out are removed. A user you keep
and give no password keeps the stored password.

## Things to know

- Basic authentication sends the password with every request. **Use it only on hosts
  served over HTTPS** ([HTTPS](https.md)). With Force HTTPS on, the plain-HTTP side of a
  restricted host only redirects (it never asks for a password), and the restriction
  applies after the redirect. Without Force HTTPS both the HTTP and the HTTPS side
  ask for credentials.
- The address check uses the address of the connection that reaches Traefik. If another
  proxy, or network address translation (for example by the container runtime), sits in
  front of Traefik, the address Traefik sees may not be the visitor's. Test the list
  from an allowed and from a blocked address before you rely on it.
- A list that hosts use cannot be deleted; the message names the first domain of each
  host. Changing a list reloads Traefik's configuration without restarting it.
- Viewers can see lists and their users' names but never password hashes, and cannot
  change anything.

## Try it

After attaching a list to a host, check from the command line (replace the names):

```sh
curl -i https://app.example.com/                       # 401 without credentials
curl -i -u alice:the-password https://app.example.com/ # reaches the upstream
```

A request from an address outside the allowed networks gets `403` before credentials are
asked.
