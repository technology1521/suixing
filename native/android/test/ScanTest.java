package com.codex666ai.suixing;

import java.nio.charset.StandardCharsets;
import java.util.Base64;
import java.util.Arrays;
import java.util.Collections;
import com.google.zxing.BarcodeFormat;
import com.google.zxing.EncodeHintType;
import com.google.zxing.common.BitMatrix;
import com.google.zxing.qrcode.QRCodeWriter;
import com.google.zxing.qrcode.decoder.ErrorCorrectionLevel;

/** Offline, deterministic camera and screenshot recognition with synthetic invitations. */
public final class ScanTest {
    private static String link(String value) {
        return "suixing://pair/" + Base64.getUrlEncoder().withoutPadding()
                .encodeToString(value.getBytes(StandardCharsets.UTF_8));
    }

    private static void check(String payload, String expected) throws Exception {
        if (!expected.isEmpty() && !expected.equals(PairLink.scanned(payload))) {
            throw new AssertionError("PairLink " + payload.length());
        }
        BitMatrix code = new QRCodeWriter().encode(payload, BarcodeFormat.QR_CODE, 432, 432,
                Collections.singletonMap(EncodeHintType.ERROR_CORRECTION, ErrorCorrectionLevel.M));
        for (int angle = 0; angle < 360; angle += 90) {
            for (boolean inverted : new boolean[] {false, true}) {
                int width = 1280, height = 720;
                byte[] nv21 = new byte[width * height * 3 / 2];
                int[] screenshot = new int[width * height];
                Arrays.fill(nv21, (byte) (inverted ? 17 : 231));
                Arrays.fill(screenshot, inverted ? 0xff101915 : 0xfff8f9f5);
                // Terminal text above and below the QR prevents pure-image shortcuts.
                for (int i = 0; i < 75; ++i) {
                    for (int y = 0; y < 14; ++y) {
                        int start = (y + 14) * width + i * 11;
                        int end = (y + 590) * width + i * 11;
                        byte ink = (byte) (inverted ? 231 : 17);
                        int rgb = inverted ? 0xfff8f9f5 : 0xff101915;
                        Arrays.fill(nv21, start + 380, start + 384, ink);
                        Arrays.fill(nv21, end + 380, end + 384, ink);
                        Arrays.fill(screenshot, start + 24, start + 28, rgb);
                        Arrays.fill(screenshot, end + 24, end + 28, rgb);
                    }
                }
                for (int y = 0; y < code.getHeight(); y++) {
                    for (int x = 0; x < code.getWidth(); x++) {
                        boolean dark = code.get(x, y) != inverted;
                        nv21[(y + 125) * width + x + 398] = (byte) (dark ? 17 : 231);
                        screenshot[(y + 45) * width + x + 40] = dark ? 0xff101915 : 0xfff8f9f5;
                    }
                }
                String camera = QrDecoder.camera(nv21, width, height);
                if (!expected.equals(camera)) {
                    throw new AssertionError("Camera " + angle + " inverted " + inverted +
                            " payload size " + payload.length() + " result " + (camera == null ? -1 : camera.length()));
                }
                if (!expected.equals(QrDecoder.picture(width, height, screenshot))) {
                    throw new AssertionError("Screenshot " + angle + " inverted " + inverted);
                }
            }
            code.rotate90();
        }
    }

    public static void main(String[] args) throws Exception {
        String relay = "https://relay.example.org#code=123456789012";
        String direct = "https://192.168.29.20:18859#sha256="
                + "1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef&code=012345678901";
        for (String connection : new String[] {direct, relay}) {
            check(link(connection), connection);
            check(connection, connection);
        }
        check("https://example.org/other", "");
        check(link("http://example.org#code=123456789012"), "");
        check(link(relay) + "?action=connect", "");
        for (String invalid : new String[] {"https://example.org", relay + " ", link(direct) + "=",
                "https://example.org/#code=123456789012", "https://a@b.example.org#code=123456789012",
                relay + "&other=3", direct.replace("sha256=", "sha256=z")}) {
            if (PairLink.scanned(invalid) != null) throw new AssertionError("Malformed link");
        }
        if (QrDecoder.camera(new byte[50], 1280, 720) != null ||
                QrDecoder.camera(new byte[1280 * 720], 1280, 720) != null) throw new AssertionError("No QR");
        System.out.println("PASS 112 rotated camera and picture cases, malformed links and empty frames");
    }
}
