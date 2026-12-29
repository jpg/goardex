# Security

Goardex reads files that may come from anywhere. `Open`, `Join`, `Verify`, `live.Read`,
`live.Map`, `goarbell.Open` and every search must return an error for a file that is not valid,
or answer from what it says. They must never crash, never read outside the data, and never
allocate more than the size of the file can explain. A case where one of them does is a security
problem.

So is a request to `goardex serve` or `goarbell serve` that stops the server, reads a file that it
should not, or puts a script into the search page.

These are not, because the documentation rules them out:

- changing data while an `Index` from `Open` still uses it
- using an `Index` from `live.Map` after its `Close`
- a changed value in a file that still looks valid; only `Verify` looks for those
- a search that finds pages in another `site` or `language` when it leaves these out; they are
  filters, and do not keep pages from anybody
- a server that anybody can reach and that has no proxy in front of it, for HTTPS and rate limits

Please report a problem in private, with "Report a vulnerability" on the Security tab of this
repository. Say which version and processor you use, and attach the file or the request if you can.

Fixes go into the latest release.
