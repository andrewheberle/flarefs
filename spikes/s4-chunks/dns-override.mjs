// Spike S4 only: with S4_DNS set, Node resolves names through that server,
// for a machine whose resolver doesn't yet know the Worker's name.
import dns from "node:dns";

const server = process.env.S4_DNS;
if (server) {
  const resolver = new dns.Resolver();
  resolver.setServers([server]);
  const original = dns.lookup;
  dns.lookup = (host, options, callback) => {
    if (typeof options === "function") [callback, options] = [options, {}];
    if (typeof options === "number") options = { family: options };
    resolver.resolve4(host, (err, addrs) => {
      if (err) return original(host, options, callback);
      if (options.all) return callback(null, addrs.map((address) => ({ address, family: 4 })));
      callback(null, addrs[0], 4);
    });
  };
}
