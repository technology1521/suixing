package com.codex666ai.suixing;

import android.app.Activity;
import android.content.res.ColorStateList;
import android.content.res.Configuration;
import android.graphics.Color;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
import android.graphics.drawable.RippleDrawable;
import android.text.Editable;
import android.text.InputFilter;
import android.text.TextUtils;
import android.text.TextWatcher;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.view.inputmethod.EditorInfo;
import android.widget.EditText;
import android.widget.ImageView;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;
import java.util.function.Consumer;

/** Native views with density-independent spacing and a shared, high-contrast palette. */
final class Ui {
    static final int FULL = ViewGroup.LayoutParams.MATCH_PARENT;
    static final int WRAP = ViewGroup.LayoutParams.WRAP_CONTENT;
    final Activity context;
    final boolean night;
    final int paper, surface, ink, muted, line, green, tint, soft, warn, amber, red;
    private final float density;

    Ui(Activity context) {
        this.context = context;
        night = (context.getResources().getConfiguration().uiMode
                & Configuration.UI_MODE_NIGHT_MASK) == Configuration.UI_MODE_NIGHT_YES;
        density = context.getResources().getDisplayMetrics().density;
        paper = tone(0xfff8f9f5, 0xff101915);
        surface = tone(0xffffffff, 0xff1b2721);
        ink = tone(0xff142f26, 0xffe5f2eb);
        muted = tone(0xff556a60, 0xffb1c6ba);
        line = tone(0xffdce5de, 0xff354a3f);
        green = tone(0xff006f50, 0xff7cdeb5);
        tint = tone(0xffdcf2e5, 0xff163e32);
        soft = tone(0xffecf0e9, 0xff24352e);
        warn = tone(0xfffff1dc, 0xff433323);
        amber = tone(0xff815006, 0xffffd198);
        red = tone(0xffa13023, 0xffffb0a5);

    }

    private int tone(int light, int dark) { return night ? dark : light; }
    int dp(int size) { return Math.round(density * size); }

    <T extends View> T pad(T v, int h, int vertical) {
        v.setPadding(dp(h), dp(vertical), dp(h), dp(vertical));
        return v;
    }

    LinearLayout col() {
        LinearLayout result = new LinearLayout(context);
        result.setOrientation(LinearLayout.VERTICAL);
        return result;
    }

    LinearLayout row() {
        LinearLayout result = new LinearLayout(context);
        result.setOrientation(LinearLayout.HORIZONTAL);
        result.setGravity(Gravity.CENTER_VERTICAL);
        result.setBaselineAligned(false);
        return result;
    }

    <T extends View> T add(LinearLayout parent, T v) {
        parent.addView(v, new LinearLayout.LayoutParams(
                parent.getOrientation() == LinearLayout.VERTICAL ? FULL : WRAP, WRAP));
        return v;
    }

    <T extends View> T grow(LinearLayout parent, T v) {
        boolean horizontal = parent.getOrientation() == LinearLayout.HORIZONTAL;
        parent.addView(v, new LinearLayout.LayoutParams(horizontal ? 0 : FULL,
                horizontal ? WRAP : 0, 1));
        return v;
    }

    void gap(LinearLayout parent, int dp) {
        boolean row = parent.getOrientation() == LinearLayout.HORIZONTAL;
        View space = new View(context);
        space.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
        parent.addView(space, row ? dp(dp) : 1, row ? 1 : dp(dp));
    }

    void divider(LinearLayout parent) {
        View v = new View(context);
        v.setBackgroundColor(line);
        parent.addView(v, FULL, Math.max(1, dp(1)));
    }

    GradientDrawable shape(int color, int radius, boolean outline) {
        GradientDrawable background = new GradientDrawable();
        background.setColor(color);
        background.setCornerRadius(dp(radius));
        if (outline) background.setStroke(Math.max(1, dp(1)), line);
        return background;
    }

    <T extends View> T click(T v, int color, int radius, boolean outline, Runnable action) {
        v.setBackground(new RippleDrawable(ColorStateList.valueOf(0x23009368),
                shape(color, radius, outline), shape(Color.WHITE, radius, false)));
        v.setOnClickListener(view -> action.run());
        v.setFocusable(true);
        return v;
    }

    void enable(View v, boolean enabled) {
        v.setEnabled(enabled);
        v.setAlpha(enabled ? 1f : 0.44f);
    }

    TextView text(String label, int size, int color, boolean bold) {
        TextView v = new TextView(context);
        v.setText(label);
        v.setTextSize(size);
        v.setTextColor(color);
        v.setIncludeFontPadding(false);
        v.setLineSpacing(dp(3), 1);
        if (bold) v.setTypeface(Typeface.DEFAULT_BOLD);
        return v;
    }

    TextView small(String s) { return text(s, 14, muted, false); }

    TextView single(String s, int size, int color, boolean bold) {
        TextView v = text(s, size, color, bold);
        v.setSingleLine(true);
        v.setEllipsize(TextUtils.TruncateAt.END);
        return v;
    }

    TextView centered(TextView v) {
        v.setGravity(Gravity.CENTER);
        return v;
    }

    TextView button(String label, int background, int foreground, boolean border, Runnable action) {
        TextView v = pad(centered(text(label, 16, foreground, true)), 14, 12);
        v.setMinHeight(dp(50));
        v.setAccessibilityDelegate(new View.AccessibilityDelegate() {
            @Override public void onInitializeAccessibilityNodeInfo(View host,
                    android.view.accessibility.AccessibilityNodeInfo info) {
                super.onInitializeAccessibilityNodeInfo(host, info);
                info.setClassName("android.widget.Button");
            }
        });
        return click(v, background, 15, border, action);
    }

    TextView primary(String label, Runnable action) {
        return button(label, green, night ? paper : Color.WHITE, false, action);
    }

    TextView ghost(String label, Runnable action) {
        return button(label, surface, ink, true, action);
    }

    TextView link(String label, int color, Runnable action) {
        TextView v = button(label, Color.TRANSPARENT, color, false, action);
        v.setTextSize(14);
        v.setMinHeight(dp(46));
        return pad(v, 8, 8);
    }

    ImageView logo(int size) {
        ImageView image = new ImageView(context);
        image.setImageResource(context.getApplicationInfo().icon);
        image.setScaleType(ImageView.ScaleType.FIT_CENTER);
        image.setAdjustViewBounds(true);
        image.setMaxWidth(dp(size));
        image.setMaxHeight(dp(size));
        image.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
        return image;
    }

    UiArt icon(String path, int color, int size) {
        return new UiArt(this, path, color, size);
    }

    UiArt iconButton(String path, String description, Runnable action) {
        UiArt art = icon(path, ink, 48);
        art.setContentDescription(description);
        return click(art, Color.TRANSPARENT, 24, false, action);
    }

    LinearLayout brand() {
        LinearLayout header = pad(row(), 18, 5);
        header.setMinimumHeight(dp(58));
        header.addView(logo(31), dp(31), dp(31));
        gap(header, 8);
        add(header, text("随行", 20, ink, true));
        gap(header, 6);
        grow(header, single("· Codex", 15, muted, true));
        return header;
    }

    LinearLayout heading(String title, Runnable back) {
        LinearLayout header = pad(row(), 6, 5);
        add(header, iconButton("back", "返回", back));
        grow(header, single(title, 19, ink, true));
        return header;
    }

    TextView notice(String message, int bg, int fg) {
        TextView v = pad(text(message, 14, fg, false), 14, 11);
        v.setBackground(shape(bg, 14, false));
        v.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        return v;
    }

    EditText field(String hint, int inputType, int maxSize) {
        EditText f = new EditText(context);
        f.setBackground(shape(surface, 15, true));
        f.setTextSize(16);
        f.setTextColor(ink);
        f.setHintTextColor(muted);
        f.setHint(hint);
        f.setContentDescription(hint);
        f.setSingleLine(true);
        f.setInputType(inputType);
        f.setImportantForAutofill(View.IMPORTANT_FOR_AUTOFILL_NO);
        f.setImeOptions(EditorInfo.IME_ACTION_DONE | EditorInfo.IME_FLAG_NO_PERSONALIZED_LEARNING |
                EditorInfo.IME_FLAG_NO_EXTRACT_UI);
        f.setSaveEnabled(false);
        f.setFilters(new InputFilter[] {new InputFilter.LengthFilter(maxSize)});
        f.setMinHeight(dp(50));
        return pad(f, 15, 11);
    }

    void watch(EditText v, Consumer<String> consumer) {
        v.addTextChangedListener(new TextWatcher() {
            public void beforeTextChanged(CharSequence s, int start, int count, int after) {}
            public void onTextChanged(CharSequence s, int start, int before, int count) {}
            public void afterTextChanged(Editable e) { consumer.accept(e.toString()); }
        });
    }

    ScrollView scroll(LinearLayout body) {
        ScrollView s = new ScrollView(context);
        s.setFillViewport(true);
        s.setOverScrollMode(View.OVER_SCROLL_IF_CONTENT_SCROLLS);
        s.setVerticalScrollBarEnabled(false);
        s.addView(body, new ScrollView.LayoutParams(FULL, WRAP));
        return s;
    }
}
