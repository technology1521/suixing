package com.codex666ai.suixing;

import java.nio.charset.StandardCharsets;
import java.util.Base64;

/** Decode a QR link locally. The caller must present the form before any network action. */
final class PairLink {
    private static final String PREFIX = "suixing://pair/";
    private PairLink() {}

    static String decode(String value) {
        if (value == null || value.length() > 800 || !value.startsWith(PREFIX)) return null;
        String body = value.substring(PREFIX.length());
        if (!body.matches("[A-Za-z0-9_-]+")) return null;
        try {
            byte[] bytes = Base64.getUrlDecoder().decode(body);
            if (!Base64.getUrlEncoder().withoutPadding().encodeToString(bytes).equals(body)) return null;
            return connection(new String(bytes, StandardCharsets.US_ASCII));
        } catch (IllegalArgumentException ignored) { return null; }
    }

    static String scanned(String value) {
        return value != null && value.startsWith(PREFIX) ? decode(value) : connection(value);
    }

    private static String connection(String plain) {
        if (plain == null || plain.length() > 512 || !plain.startsWith("https://") ||
                plain.indexOf('/', 8) != -1 || !plain.matches("[!-~]+")) return null;
        try {
            WireHttp.Address address = WireHttp.parse(plain);
            if (address.code.isEmpty()) return null;
            return address.site + (address.pin == null ? "#code=" : "&code=") + address.code;
        } catch (Exception ignored) { return null; }
    }
}
