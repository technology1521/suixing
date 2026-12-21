package com.codex666ai.suixing;

import android.graphics.Canvas;
import android.graphics.Color;
import android.graphics.Paint;
import android.graphics.Path;
import android.view.View;

/** Vector line art for the device illustrations, list icons and action buttons. */
final class UiArt extends View {
    private final Ui ui;
    private final String symbol;
    private final int color, size;
    private final Paint paint = new Paint(Paint.ANTI_ALIAS_FLAG);
    private final Path path = new Path();

    UiArt(Ui ui, String symbol, int color, int size) {
        super(ui.context);
        this.ui = ui;
        this.symbol = symbol;
        this.color = color;
        this.size = ui.dp(size);
        paint.setStrokeCap(Paint.Cap.ROUND);
        paint.setStrokeJoin(Paint.Join.ROUND);
    }

    @Override protected void onMeasure(int w, int h) {
        setMeasuredDimension(resolveSize(size, w), resolveSize(size, h));
    }

    private void line(Canvas c, float... coords) {
        path.rewind();
        path.moveTo(coords[0], coords[1]);
        for (int i = 2; i < coords.length; i += 2) {
            path.lineTo(coords[i], coords[i+1]);
        }
        c.drawPath(path, paint);
    }

    private void stroke(int color, float width) {
        paint.setColor(color);
        paint.setStrokeWidth(width);
        paint.setStyle(Paint.Style.STROKE);
    }

    private void fill(int color) {
        paint.setColor(color);
        paint.setStyle(Paint.Style.FILL);
    }

    private void hero(Canvas c) {
        float scale = Math.min(getWidth() / 296f, getHeight() / 170f);
        c.translate((getWidth() - 296 * scale) / 2, (getHeight() - 170 * scale) / 2);
        c.scale(scale, scale);
        fill(ui.line);
        for (int i = 12; i <= 285; i += 13) {
            for (int j = 15; j <= 155; j += 13) {
                if (Math.hypot((i - 148) / 140f, (j - 85) / 79f) < 1) {
                    c.drawCircle(i, j, 1.05f, paint);
                }
            }
        }
        fill(ui.soft);
        c.drawOval(30, 132, 264, 153, paint);
        c.save();
        c.rotate(-6, 112, 88);
        fill(ui.surface);
        c.drawRoundRect(48, 32, 206, 129, 12, 12, paint);
        stroke(ui.ink, 2.8f);
        c.drawRoundRect(48, 32, 206, 129, 12, 12, paint);
        fill(0xff05654e);
        c.drawRoundRect(55, 39, 199, 121, 8, 8, paint);
        stroke(0xffd2fa8b, 4.5f);
        line(c, 72, 58, 82, 66, 72, 74);
        line(c, 91, 74, 102, 74);
        stroke(0xff8ddabe, 3.2f);
        line(c, 72, 91, 127, 91);
        line(c, 137, 91, 153, 91);
        line(c, 72, 102, 105, 102);
        fill(ui.surface);
        c.drawRoundRect(34, 122, 223, 134, 6, 6, paint);
        stroke(ui.ink, 2.8f);
        c.drawRoundRect(34, 122, 223, 134, 6, 6, paint);
        c.restore();
        c.save();
        c.rotate(9, 206, 92);
        fill(ui.ink);
        c.drawRoundRect(174, 41, 241, 149, 12, 12, paint);
        fill(ui.surface);
        c.drawRoundRect(170, 38, 237, 146, 12, 12, paint);
        stroke(ui.ink, 2.8f);
        c.drawRoundRect(170, 38, 237, 146, 12, 12, paint);
        line(c, 198, 45, 209, 45);
        line(c, 198, 138, 209, 138);
        fill(0xffc8ef8c);
        c.drawRoundRect(178, 58, 217, 81, 5, 5, paint);
        stroke(0xff356644, 2.4f);
        line(c, 185, 66, 207, 66);
        line(c, 185, 73, 198, 73);
        fill(0xff007654);
        c.drawRoundRect(189, 90, 229, 111, 5, 5, paint);
        stroke(Color.WHITE, 2.5f);
        line(c, 196, 100, 221, 100);
        c.restore();
        stroke(ui.green, 2.3f);
        line(c, 22, 69, 36, 69);
        line(c, 29, 62, 29, 76);
        line(c, 226, 10, 229, 19, 238, 22, 229, 25, 226, 34, 223, 25, 214, 22,
                223, 19, 226, 10);
        fill(ui.green);
        c.drawCircle(103, 18, 3.5f, paint);
    }

    @Override protected void onDraw(Canvas c) {
        super.onDraw(c);
        if ("hero".equals(symbol)) {
            hero(c);
            return;
        }
        int diameter = Math.min(Math.min(getWidth(), getHeight()), ui.dp(24));
        c.translate((getWidth() - diameter) / 2f, (getHeight() - diameter) / 2f);
        c.scale(diameter / 24f, diameter / 24f);
        stroke(color, 1.85f);
        switch (symbol) {
            case "back":
                line(c, 14.5f, 4, 6.5f, 12, 14.5f, 20);
                break;
            case "down":
                line(c, 6, 9, 12, 15, 18, 9);
                break;
            case "refresh":
                c.drawArc(4, 4, 20, 20, -145, 300, false, paint);
                line(c, 4, 3, 4, 9, 10, 9);
                break;
            case "send":
                line(c, 12, 20, 12, 4);
                line(c, 5, 11, 12, 4, 19, 11);
                break;
            case "stop":
                fill(color);
                c.drawRoundRect(6, 6, 18, 18, 2, 2, paint);
                break;
            case "desktop":
                c.drawRoundRect(2.5f, 4, 21.5f, 17, 2.5f, 2.5f, paint);
                line(c, 12, 17, 12, 21);
                line(c, 8, 21, 16, 21);
                break;
            case "folder":
                line(c, 3, 8, 3, 5, 9, 5, 11, 8, 21, 8, 21, 19, 3, 19, 3, 8, 11, 8);
                break;
            case "archive":
                c.drawRoundRect(4, 6, 20, 20, 2, 2, paint);
                c.drawRoundRect(2.5f, 4, 21.5f, 9, 1.5f, 1.5f, paint);
                line(c, 10, 13, 14, 13);
                break;
            case "chat":
                c.drawRoundRect(3, 4, 21, 18, 4, 4, paint);
                line(c, 6, 18, 5, 21, 10, 18);
                line(c, 8, 9, 16, 9);
                line(c, 8, 13, 13, 13);
                break;
            case "run":
                c.drawArc(4, 4, 20, 20, -90, 285, false, paint);
                line(c, 12, 8, 12, 12, 15, 14);
                break;
            case "settings":
                fill(color);
                for (int i = 5; i <= 19; i += 7) c.drawCircle(i, 12, 1.8f, paint);
                break;
            case "search":
                c.drawCircle(10.5f, 10.5f, 7, paint);
                line(c, 16, 16, 21, 21);
                break;
            case "close":
                line(c, 6, 6, 18, 18);
                line(c, 18, 6, 6, 18);
                break;
        }
    }
}
