"""Build reproducible .rsrc resources for Go's internal Windows linker.

Run from any directory with Python 3 and Pillow when the logo/version changes.
No Windows SDK or resource compiler is needed for a regular build.
"""
from io import BytesIO
from pathlib import Path
from struct import pack, pack_into

from PIL import Image, ImageDraw

folder = Path(__file__).resolve().parent
version = (1, 5, 1, 0)
manifest = b'''<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
  <assemblyIdentity name="Suixing.Companion" type="win32" version="1.5.1.0" processorArchitecture="*"/>
  <trustInfo xmlns="urn:schemas-microsoft-com:asm.v3"><security><requestedPrivileges>
    <requestedExecutionLevel level="asInvoker" uiAccess="false"/>
  </requestedPrivileges></security></trustInfo>
  <application xmlns="urn:schemas-microsoft-com:asm.v3"><windowsSettings>
    <dpiAware xmlns="http://schemas.microsoft.com/SMI/2005/WindowsSettings">true</dpiAware>
  </windowsSettings></application>
  <compatibility xmlns="urn:schemas-microsoft-com:compatibility.v1"><application>
    <supportedOS Id="{8e0f7a12-bfb3-4fe8-b9a5-48fd50a15a9a}"/>
  </application></compatibility>
  <dependency><dependentAssembly>
    <assemblyIdentity name="Microsoft.Windows.Common-Controls" type="win32" version="6.0.0.0"
      processorArchitecture="*" publicKeyToken="6595b64144ccf1df" language="*"/>
  </dependentAssembly></dependency>
</assembly>'''


def align(buf):
    return buf + b'\0' * (-len(buf) % 4)


def wide(s):
    return (s + '\0').encode('utf-16le')


def ver(key, value=b'', children=b''):
    string = isinstance(value, str)
    value = wide(value) if string else value
    data = align(pack('<3H', 0, len(value) // (2 if string else 1), int(string or not value)) + wide(key))
    data += value
    if children:
        data = align(data) + children
    return align(pack('<H', len(data)) + data[2:])


def version_data():
    a, b, c, d = version
    numbers = [a << 16 | b, c << 16 | d]
    fixed = pack('<13I', 0xFEEF04BD, 0x10000, *numbers, *numbers, 63, 0, 0x40004, 1, 0, 0, 0)
    strings = dict(FileDescription='随行 · Codex 电脑连接器', ProductName='随行',
                   FileVersion='.'.join(map(str, version)), ProductVersion='.'.join(map(str, version[:3])))
    table = ver('080404B0', children=b''.join(ver(k, v) for k, v in strings.items()))
    langs = ver('Translation', pack('<HH', 0x804, 1200))
    return ver('VS_VERSION_INFO', fixed, ver('StringFileInfo', children=table) + ver('VarFileInfo', children=langs))


def resources():
    src = Image.open(folder.parents[1] / 'web/icon-512.png').convert('RGBA')
    mask = Image.new('L', src.size)
    ImageDraw.Draw(mask).rounded_rectangle((0, 0, src.width-1, src.height-1), 116, fill=255)
    src.putalpha(mask)
    icons, group = {}, []
    for i, width in enumerate((16, 20, 24, 32, 40, 48, 64, 96, 128, 256), 1):
        output = BytesIO()
        src.resize((width, width), Image.Resampling.LANCZOS).save(output, 'PNG')
        icons[i] = output.getvalue()
        group.append(pack('<4B2HIH', width % 256, width % 256, 0, 0, 1, 32, len(icons[i]), i))
    icon_group = pack('<3H', 0, 1, len(group)) + b''.join(group)
    return {3: icons, 14: {1: icon_group}, 16: {1: version_data()}, 24: {1: manifest}}


def section(res):
    # PE resource tree: type, identifier, language, data descriptor, bytes.
    buf = bytearray()
    leaves = []

    def directory(items, level):
        pos = len(buf)
        buf.extend(pack('<II4H', 0, 0, 0, 0, 0, len(items)) + bytes(8 * len(items)))
        for i, (num, value) in enumerate(sorted(items.items())):
            off = len(buf)
            if level < 2:
                directory(value if level == 0 else {0x804 if isinstance(value, bytes) and value[6:8] == b'V\x00' else 0: value}, level + 1)
                off |= 0x80000000
            else:
                leaves.append((off, value))
                buf.extend(bytes(16))
            pack_into('<II', buf, pos + 16 + i * 8, num, off)

    directory(res, 0)
    for pos, content in leaves:
        pack_into('<4I', buf, pos, len(buf), len(content), 0, 0)
        buf.extend(align(content))
    return bytes(buf), [p for p, _ in leaves]


data, offsets = section(resources())
for platform, machine, kind in [('amd64', 0x8664, 3), ('arm64', 0xAA64, 2)]:
    relocs = b''.join(pack('<IIH', pos, 0, kind) for pos in offsets)
    head = pack('<HHIIIHH', machine, 1, 0, 60 + len(data) + len(relocs), 1, 0, 0)
    head += pack('<8sIIIIIIHHI', b'.rsrc', 0, 0, len(data), 60, 60 + len(data), 0, len(offsets), 0, 0x40000040)
    symbol = pack('<8sIhHBBI', b'.rsrc', 0, 1, 0, 3, 0, 4)
    (folder / f'icon_windows_{platform}.syso').write_bytes(head + data + relocs + symbol)
