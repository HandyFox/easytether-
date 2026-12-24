package com.reflecttether;

import android.Manifest;
import android.app.Activity;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.content.res.ColorStateList;
import android.graphics.Color;
import android.graphics.Typeface;
import android.graphics.drawable.Drawable;
import android.graphics.drawable.GradientDrawable;
import android.graphics.drawable.StateListDrawable;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.provider.Settings;
import android.view.View;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;
import java.util.Locale;

/** One screen, one main button. Works with a keypad (arrows and OK) or by touch. */
public class MainActivity extends Activity {
    private static final int INK = 0xffe7eeea, SOFT = 0xffa2b0a8, GO = 0xff5fd0a5, WARN = 0xffffb38f;

    private final Handler handler = new Handler();
    private TextView title, detail, name, pass, nameLabel, passLabel, usage;
    private Button main, wifi;
    private boolean asked;

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        LinearLayout page = new LinearLayout(this);
        page.setOrientation(LinearLayout.VERTICAL);
        page.setPadding(dp(14), dp(10), dp(14), dp(14));
        title = text(page, 24, INK, true);
        detail = text(page, 15, SOFT, false);
        nameLabel = text(page, 14, SOFT, false);
        name = text(page, 17, INK, true);
        passLabel = text(page, 14, SOFT, false);
        pass = text(page, 22, GO, true);
        pass.setTypeface(Typeface.MONOSPACE, Typeface.BOLD);
        nameLabel.setText("Network name");
        passLabel.setText("Password");
        main = button(page);
        main.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                if (ShareState.running) stopService(new Intent(MainActivity.this, ShareService.class));
                else begin();
                handler.postDelayed(tick, 150);
            }
        });
        wifi = button(page);
        wifi.setText("Wi-Fi settings");
        wifi.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                try {
                    startActivity(new Intent(Settings.ACTION_WIFI_SETTINGS));
                } catch (RuntimeException e) {
                    startActivity(new Intent(Settings.ACTION_SETTINGS));
                }
            }
        });
        usage = text(page, 14, SOFT, false);
        ScrollView scroll = new ScrollView(this);
        scroll.setFillViewport(true);
        scroll.addView(page);
        setContentView(scroll);
        main.requestFocus();
        // Opening the app is the request to share. This is also how the computer starts it over USB.
        if (state == null) begin();
    }

    @Override
    protected void onNewIntent(Intent intent) {
        super.onNewIntent(intent);
        if (!ShareState.running) begin();
    }

    private void begin() {
        if (Build.VERSION.SDK_INT >= 23 && !asked
                && checkSelfPermission(Manifest.permission.ACCESS_FINE_LOCATION) != PackageManager.PERMISSION_GRANTED) {
            asked = true;
            requestPermissions(new String[]{Manifest.permission.ACCESS_FINE_LOCATION, Manifest.permission.ACCESS_COARSE_LOCATION}, 1);
        }
        // Start either way: USB needs no permission.
        Intent i = new Intent(this, ShareService.class);
        if (Build.VERSION.SDK_INT >= 26) Newer.startForegroundService(this, i);
        else startService(i);
        ShareState.running = true;
    }

    @Override
    public void onRequestPermissionsResult(int code, String[] names, int[] results) {
        if (ShareState.running) begin(); // tells the service to try Wi-Fi again
    }

    @Override
    protected void onResume() {
        super.onResume();
        tick.run();
    }

    @Override
    protected void onPause() {
        handler.removeCallbacks(tick);
        super.onPause();
    }

    private final Runnable tick = new Runnable() {
        public void run() {
            draw();
            handler.removeCallbacks(this);
            handler.postDelayed(this, 1000);
        }
    };

    private void draw() {
        boolean on = ShareState.running;
        String ssid = ShareState.ssid, key = ShareState.pass, problem = ShareState.wifiProblem;
        boolean network = on && ssid != null && key != null;
        put(title, on ? "Sharing" : "Not sharing");
        title.setTextColor(on ? GO : INK);
        String say;
        int color = SOFT;
        if (!on) say = "Press Start to share this phone's internet.";
        else if (!ShareState.online) {
            say = "This phone has no internet right now. Check mobile data and signal.";
            color = WARN;
        } else if (problem != null) {
            say = problem;
            color = WARN;
        } else if (!network) say = "Starting Wi-Fi Direct. USB is ready.";
        else say = ShareState.onWifi ? "Sharing this phone's Wi-Fi. Leave that Wi-Fi to use mobile data." : "Choose Connect in ReflectTether on your computer.";
        put(detail, say);
        detail.setTextColor(color);
        for (View v : new View[]{nameLabel, name, passLabel, pass}) v.setVisibility(network ? View.VISIBLE : View.GONE);
        if (network) {
            put(name, ssid);
            put(pass, key);
        }
        put(main, on ? "Stop" : "Start");
        wifi.setVisibility(on && problem != null && problem.startsWith("Turn on Wi-Fi") ? View.VISIBLE : View.GONE);
        usage.setVisibility(on ? View.VISIBLE : View.GONE);
        put(usage, String.format(Locale.US, "%.1f MB shared", ShareState.bytes / 1e6));
    }

    private static void put(TextView v, String s) {
        if (!s.contentEquals(v.getText())) v.setText(s);
    }

    private int dp(float v) {
        return Math.round(v * getResources().getDisplayMetrics().density);
    }

    private TextView text(LinearLayout page, int sp, int color, boolean bold) {
        TextView t = new TextView(this);
        t.setTextSize(sp);
        t.setTextColor(color);
        if (bold) t.setTypeface(Typeface.DEFAULT_BOLD);
        t.setPadding(0, 0, 0, dp(bold ? 6 : 3));
        page.addView(t);
        return t;
    }

    private Button button(LinearLayout page) {
        Button b = new Button(this);
        b.setAllCaps(false);
        b.setTextSize(18);
        b.setStateListAnimator(null);
        b.setMinHeight(dp(46));
        // Filled when selected, so keypad users always see where OK will land.
        int[][] states = {{android.R.attr.state_focused}, {android.R.attr.state_pressed}, {}};
        b.setTextColor(new ColorStateList(states, new int[]{0xff0b1a14, 0xff0b1a14, INK}));
        StateListDrawable back = new StateListDrawable();
        back.addState(states[0], box(GO, GO));
        back.addState(states[1], box(GO, GO));
        back.addState(states[2], box(Color.TRANSPARENT, SOFT));
        b.setBackground(back);
        LinearLayout.LayoutParams p = new LinearLayout.LayoutParams(LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT);
        p.setMargins(0, dp(6), 0, dp(8));
        page.addView(b, p);
        return b;
    }

    private Drawable box(int fill, int line) {
        GradientDrawable d = new GradientDrawable();
        d.setColor(fill);
        d.setCornerRadius(dp(9));
        d.setStroke(dp(2), line);
        return d;
    }
}
