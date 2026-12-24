import com.reflecttether.core.Relay;
import com.reflecttether.core.Upstream;
import java.net.*;

/**
 * Runs the phone's real networking code on a desktop, for tests.
 * Usage: PhoneSimulator listenAddress dnsServer [fromIp=toIp]
 * With a mapping, every other address is refused, so a test cannot loop through the real network.
 */
public class PhoneSimulator {
    public static void main(final String[] a) throws Exception {
        final InetAddress dns = InetAddress.getByName(a[1]);
        final String[] map = a.length > 2 ? a[2].split("=") : null;
        Relay relay = new Relay(new Upstream() {
            public InetAddress[] dnsServers() { return new InetAddress[]{dns}; }
            public String info(boolean trusted) {
                return "{\"app\":\"ReflectTether\",\"version\":1,\"name\":\"Simulator\",\"online\":true}";
            }
            public InetAddress map(InetAddress ip) {
                try {
                    if (map != null && ip.getHostAddress().equals(map[0])) return InetAddress.getByName(map[1]);
                } catch (UnknownHostException ignored) { }
                if (map != null) throw new SecurityException("only the mapped address is served");
                return ip;
            }
        });
        relay.testMode = map != null || dns.isLoopbackAddress();
        ServerSocket server = new ServerSocket();
        server.setReuseAddress(true);
        server.bind(new InetSocketAddress(a[0], Relay.PORT), 128);
        System.out.println("ready");
        while (true) relay.serve(Relay.peer(server.accept()), false);
    }
}
