package com.reflecttether;

import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.content.SharedPreferences;
import android.content.pm.PackageManager;
import android.net.wifi.WifiManager;
import android.net.wifi.p2p.WifiP2pGroup;
import android.net.wifi.p2p.WifiP2pManager;
import android.os.Build;
import android.os.Handler;
import android.util.Log;
import java.security.SecureRandom;

/** Creates the phone's Wi-Fi Direct network and brings it back whenever Android drops it. */
final class DirectGroup {
    private static final int CHECK_MS = 5000;
    /** Ways to create the network, most compatible first. */
    private static final int NAMED_2GHZ = 0, NAMED_AUTO = 1, PLAIN = 2;

    private final Context context;
    private final Handler handler = new Handler();
    private WifiP2pManager manager;
    private WifiP2pManager.Channel channel;
    private int way;
    private int emptyChecks;
    private boolean stopped;
    private boolean ours;

    DirectGroup(Context context) {
        this.context = context;
    }

    void start() {
        ShareState.ssid = null;
        ShareState.pass = null;
        ShareState.wifiProblem = null;
        way = Build.VERSION.SDK_INT >= 29 ? NAMED_2GHZ : PLAIN;
        if (context.getPackageManager().hasSystemFeature(PackageManager.FEATURE_WIFI_DIRECT))
            manager = (WifiP2pManager) context.getSystemService(Context.WIFI_P2P_SERVICE);
        if (manager == null) {
            ShareState.wifiProblem = "This phone has no Wi-Fi Direct. Use a USB cable.";
            return;
        }
        IntentFilter f = new IntentFilter(WifiP2pManager.WIFI_P2P_CONNECTION_CHANGED_ACTION);
        f.addAction(WifiP2pManager.WIFI_P2P_STATE_CHANGED_ACTION);
        context.registerReceiver(changed, f);
        openChannel();
        // Clear out a network left behind by an earlier run or another app.
        if (channel != null) manager.removeGroup(channel, then("clear", 800));
        else later(1000);
    }

    void stop() {
        stopped = true;
        handler.removeCallbacksAndMessages(null);
        if (manager == null) return;
        try {
            context.unregisterReceiver(changed);
        } catch (IllegalArgumentException ignored) {
        }
        if (channel != null && ours) manager.removeGroup(channel, null);
        ShareState.ssid = null;
        ShareState.pass = null;
    }

    void retryNow() {
        if (manager != null) later(0);
    }

    private void openChannel() {
        channel = manager.initialize(context, context.getMainLooper(), new WifiP2pManager.ChannelListener() {
            public void onChannelDisconnected() {
                channel = null;
                later(2000);
            }
        });
    }

    private final Runnable check = new Runnable() {
        public void run() { check(); }
    };

    private void later(long ms) {
        handler.removeCallbacks(check);
        if (!stopped) handler.postDelayed(check, ms);
    }

    private final BroadcastReceiver changed = new BroadcastReceiver() {
        @Override
        public void onReceive(Context c, Intent i) {
            later(700);
        }
    };

    private void check() {
        if (stopped) return;
        WifiManager wifi = (WifiManager) context.getApplicationContext().getSystemService(Context.WIFI_SERVICE);
        if (!wifi.isWifiEnabled()) {
            lost();
            // Allowed because the app targets Android 9; some phones still refuse.
            ShareState.wifiProblem = wifi.setWifiEnabled(true) ? "Turning Wi-Fi on" : "Turn on Wi-Fi in Settings, or use a USB cable.";
            later(3000);
            return;
        }
        if (Build.VERSION.SDK_INT >= 23 && context.checkSelfPermission(android.Manifest.permission.ACCESS_FINE_LOCATION)
                != PackageManager.PERMISSION_GRANTED) {
            lost();
            ShareState.wifiProblem = "Allow the location permission to use Wi-Fi, or use a USB cable.";
            later(CHECK_MS);
            return;
        }
        if (channel == null) openChannel();
        if (channel == null) {
            later(CHECK_MS);
            return;
        }
        manager.requestGroupInfo(channel, new WifiP2pManager.GroupInfoListener() {
            public void onGroupInfoAvailable(WifiP2pGroup g) {
                if (stopped) return;
                if (g != null && g.isGroupOwner() && g.getPassphrase() != null) {
                    if (!g.getNetworkName().equals(ShareState.ssid)) Log.i(ShareService.TAG, "network up: " + g.getNetworkName());
                    ShareState.pass = g.getPassphrase();
                    ShareState.ssid = g.getNetworkName();
                    ShareState.wifiProblem = null;
                    ours = true;
                    emptyChecks = 0;
                    later(CHECK_MS);
                    return;
                }
                lost();
                create();
            }
        });
        later(CHECK_MS * 2); // in case Android never answers
    }

    private void lost() {
        ShareState.ssid = null;
        ShareState.pass = null;
    }

    private void create() {
        if (++emptyChecks > 2) {
            // Asked twice and still no network: try another way of asking.
            emptyChecks = 1;
            if (way < PLAIN) way++;
            else {
                ShareState.wifiProblem = "Wi-Fi Direct is not starting. Turn on Location and turn off this phone's own hotspot, or use a USB cable.";
                if (Build.VERSION.SDK_INT >= 29) way = NAMED_2GHZ;
            }
        }
        Log.i(ShareService.TAG, "creating network, way " + way);
        WifiP2pManager.ActionListener done = then("create", 2500);
        SharedPreferences saved = context.getSharedPreferences("network", 0);
        try {
            if (way == PLAIN || !Newer.createGroup(manager, channel, name(saved), password(saved),
                    way == NAMED_2GHZ ? Newer.BAND_2GHZ : Newer.BAND_AUTO, done))
                manager.createGroup(channel, done);
        } catch (SecurityException e) {
            ShareState.wifiProblem = "Allow the location permission to use Wi-Fi, or use a USB cable.";
            later(CHECK_MS);
        }
    }

    private WifiP2pManager.ActionListener then(final String what, final long wait) {
        return new WifiP2pManager.ActionListener() {
            public void onSuccess() { later(wait); }

            public void onFailure(int reason) {
                Log.i(ShareService.TAG, what + " failed, reason " + reason);
                later(wait);
            }
        };
    }

    private static String name(SharedPreferences p) {
        String s = p.getString("ssid", null);
        if (s == null) {
            s = "DIRECT-RT-Reflect-" + (1000 + new SecureRandom().nextInt(9000));
            p.edit().putString("ssid", s).apply();
        }
        return s;
    }

    /** Ten letters without look-alikes: easy to copy from a small screen, about 45 bits. */
    private static String password(SharedPreferences p) {
        String s = p.getString("pass", null);
        if (s == null) {
            String letters = "abcdefghjkmnpqrstuvwxyz";
            SecureRandom random = new SecureRandom();
            StringBuilder b = new StringBuilder();
            for (int i = 0; i < 10; i++) b.append(letters.charAt(random.nextInt(letters.length())));
            s = b.toString();
            p.edit().putString("pass", s).apply();
        }
        return s;
    }
}
