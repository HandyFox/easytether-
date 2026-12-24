package com.reflecttether;

import android.app.Notification;
import android.app.PendingIntent;
import android.app.Service;
import android.content.Context;
import android.content.Intent;
import android.net.ConnectivityManager;
import android.net.LinkProperties;
import android.net.LocalServerSocket;
import android.net.LocalSocket;
import android.net.LocalSocketAddress;
import android.net.Network;
import android.net.NetworkInfo;
import android.net.wifi.WifiManager;
import android.os.Build;
import android.os.Handler;
import android.os.IBinder;
import android.os.PowerManager;
import android.util.Log;
import com.reflecttether.core.Relay;
import com.reflecttether.core.Upstream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.InetAddress;
import java.net.InetSocketAddress;
import java.net.NetworkInterface;
import java.net.ServerSocket;
import java.net.Socket;
import java.util.ArrayList;
import java.util.List;
import org.json.JSONException;
import org.json.JSONObject;

/** Keeps sharing going while the screen is off or the phone is closed. */
public class ShareService extends Service implements Upstream {
    static final String TAG = "ReflectTether";
    private static final String USB_SOCKET = "reflecttether";
    private static final int SHELL_UID = 2000;

    private final Handler handler = new Handler();
    private Relay relay;
    private ServerSocket wifiServer;
    private LocalServerSocket usbServer;
    private DirectGroup group;
    private PowerManager.WakeLock wake;
    private WifiManager.WifiLock wifiLock;
    private volatile boolean running;
    private volatile InetAddress[] dns = {};
    private volatile long dnsRead;

    @Override
    public IBinder onBind(Intent intent) {
        return null;
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        startForeground(1, notification());
        if (!running) begin();
        else group.retryNow();
        return START_STICKY;
    }

    private void begin() {
        running = true;
        ShareState.running = true;
        relay = new Relay(this);
        PowerManager power = (PowerManager) getSystemService(POWER_SERVICE);
        wake = power.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "ReflectTether:share");
        wake.acquire();
        WifiManager wifi = (WifiManager) getApplicationContext().getSystemService(Context.WIFI_SERVICE);
        if (wifi != null) {
            wifiLock = wifi.createWifiLock(WifiManager.WIFI_MODE_FULL_HIGH_PERF, "ReflectTether");
            wifiLock.acquire();
        }
        new Thread(new Runnable() {
            public void run() { acceptWifi(); }
        }, "rt-wifi").start();
        new Thread(new Runnable() {
            public void run() { acceptUsb(); }
        }, "rt-usb").start();
        group = new DirectGroup(this);
        group.start();
        handler.post(refresh);
    }

    @Override
    public void onDestroy() {
        running = false;
        ShareState.running = false;
        ShareState.usbReady = false;
        handler.removeCallbacks(refresh);
        if (group != null) group.stop();
        try {
            if (wifiServer != null) wifiServer.close();
        } catch (IOException ignored) {
        }
        new Thread(new Runnable() {
            public void run() {
                // Closing a local socket does not wake accept(); one last connection does.
                LocalSocket poke = new LocalSocket();
                try {
                    poke.connect(new LocalSocketAddress(USB_SOCKET));
                    poke.close();
                } catch (IOException ignored) {
                }
            }
        }).start();
        if (wake != null && wake.isHeld()) wake.release();
        if (wifiLock != null && wifiLock.isHeld()) wifiLock.release();
        super.onDestroy();
    }

    // ---- Connections from the computer ----

    private void acceptWifi() {
        while (running) {
            try {
                ServerSocket server = new ServerSocket();
                wifiServer = server;
                server.setReuseAddress(true);
                server.bind(new InetSocketAddress(Relay.PORT), 128);
                while (running) {
                    Socket s = server.accept();
                    if (fromComputer(s)) relay.serve(Relay.peer(s), false);
                    else s.close();
                }
            } catch (IOException e) {
                if (running) Log.w(TAG, "Wi-Fi listener: " + e);
            } finally {
                try {
                    if (wifiServer != null) wifiServer.close();
                } catch (IOException ignored) {
                }
            }
            pause();
        }
    }

    /**
     * Serves only networks this phone hosts, all of which need its password or its cable.
     * Strangers on a cafe's Wi-Fi, or out on the internet, are turned away.
     */
    private static boolean fromComputer(Socket s) {
        InetAddress local = s.getLocalAddress();
        if ("192.168.49.1".equals(local.getHostAddress())) return true;
        try {
            NetworkInterface nic = NetworkInterface.getByInetAddress(local);
            if (nic == null) return false;
            String name = nic.getName();
            for (String ok : new String[]{"p2p", "rndis", "usb", "ncm", "bt-pan", "swlan", "softap", "ap"})
                if (name.startsWith(ok)) return true;
        } catch (IOException ignored) {
        }
        return false;
    }

    private void acceptUsb() {
        while (running) {
            try {
                usbServer = new LocalServerSocket(USB_SOCKET);
                ShareState.usbReady = true;
                while (running) {
                    LocalSocket s = usbServer.accept();
                    int uid = s.getPeerCredentials().getUid();
                    // Only the USB debugging service may connect here, not other apps on the phone.
                    if (running && (uid == SHELL_UID || uid == 0)) relay.serve(peer(s), true);
                    else s.close();
                }
            } catch (IOException e) {
                if (running) Log.w(TAG, "USB listener: " + e);
            } finally {
                ShareState.usbReady = false;
                try {
                    if (usbServer != null) usbServer.close();
                } catch (IOException ignored) {
                }
                usbServer = null;
            }
            pause();
        }
    }

    private static Relay.Peer peer(final LocalSocket s) {
        return new Relay.Peer() {
            public InputStream in() throws IOException { return s.getInputStream(); }
            public OutputStream out() throws IOException { return s.getOutputStream(); }
            public void shutdownOutput() throws IOException { s.shutdownOutput(); }
            public void setTimeout(int ms) throws IOException { s.setSoTimeout(ms); }
            public void close() throws IOException {
                try {
                    s.shutdownInput();
                    s.shutdownOutput();
                } catch (IOException ignored) {
                }
                s.close();
            }
        };
    }

    private void pause() {
        try {
            if (running) Thread.sleep(2000);
        } catch (InterruptedException ignored) {
        }
    }

    // ---- What the relay asks about the phone ----

    @Override
    public InetAddress[] dnsServers() {
        long now = System.currentTimeMillis();
        if (now - dnsRead > 3000) {
            dnsRead = now;
            dns = readDns();
        }
        return dns;
    }

    private InetAddress[] readDns() {
        List<InetAddress> found = new ArrayList<InetAddress>();
        ConnectivityManager cm = (ConnectivityManager) getSystemService(CONNECTIVITY_SERVICE);
        try {
            Network active = null;
            if (Build.VERSION.SDK_INT >= 23) {
                active = cm.getActiveNetwork();
            } else {
                NetworkInfo want = cm.getActiveNetworkInfo();
                for (Network n : cm.getAllNetworks()) {
                    NetworkInfo have = cm.getNetworkInfo(n);
                    if (want != null && have != null && have.getType() == want.getType()) active = n;
                }
            }
            LinkProperties link = active == null ? null : cm.getLinkProperties(active);
            if (link != null) found.addAll(link.getDnsServers());
            if (found.isEmpty()) {
                found.add(InetAddress.getByName("1.1.1.1"));
                found.add(InetAddress.getByName("8.8.8.8"));
            }
        } catch (IOException ignored) {
        } catch (RuntimeException e) {
            Log.w(TAG, "dns: " + e);
        }
        return found.toArray(new InetAddress[found.size()]);
    }

    @Override
    public InetAddress map(InetAddress address) {
        return address;
    }

    @Override
    public String info(boolean trusted) {
        try {
            JSONObject o = new JSONObject();
            o.put("app", "ReflectTether").put("version", 1);
            o.put("name", Build.MANUFACTURER + " " + Build.MODEL);
            o.put("online", online());
            if (trusted && ShareState.ssid != null) o.put("ssid", ShareState.ssid).put("pass", ShareState.pass);
            return o.toString();
        } catch (JSONException e) {
            return "{}";
        }
    }

    private boolean online() {
        NetworkInfo net = ((ConnectivityManager) getSystemService(CONNECTIVITY_SERVICE)).getActiveNetworkInfo();
        ShareState.onWifi = net != null && net.getType() == ConnectivityManager.TYPE_WIFI;
        return net != null && net.isConnected();
    }

    private final Runnable refresh = new Runnable() {
        public void run() {
            ShareState.online = online();
            ShareState.bytes = relay.toComputer.get() + relay.fromComputer.get();
            ShareState.connections = relay.open.get();
            handler.postDelayed(this, 1000);
        }
    };

    // ---- Notification, required while sharing in the background ----

    private Notification notification() {
        Notification.Builder b = new Notification.Builder(this);
        if (Build.VERSION.SDK_INT >= 26) Newer.useChannel(this, b);
        Intent open = new Intent(this, MainActivity.class);
        int immutable = Build.VERSION.SDK_INT >= 23 ? PendingIntent.FLAG_IMMUTABLE : 0;
        return b.setSmallIcon(R.drawable.status)
                .setContentTitle("Sharing mobile data")
                .setContentText("Open ReflectTether to stop")
                .setContentIntent(PendingIntent.getActivity(this, 0, open, immutable))
                .setOngoing(true)
                .build();
    }
}
