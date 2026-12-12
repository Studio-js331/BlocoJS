"""Gera o icon.ico do BlocoJS (pagina branca em fundo azul)."""
from PIL import Image, ImageDraw

S = 256
img = Image.new("RGBA", (S, S), (0, 0, 0, 0))
d = ImageDraw.Draw(img)
d.rounded_rectangle([8, 8, S - 8, S - 8], radius=48, fill=(37, 99, 235, 255))
d.rounded_rectangle([58, 40, S - 58, S - 40], radius=14, fill=(255, 255, 255, 255))
for i, w in enumerate([96, 110, 84, 104, 64]):
    y = 84 + i * 30
    d.rounded_rectangle([82, y, 82 + w, y + 13], radius=6, fill=(148, 163, 184, 255))
d.line([(74, 52), (74, S - 52)], fill=(248, 113, 113, 255), width=5)
img.save("icon.ico", sizes=[(16, 16), (24, 24), (32, 32), (48, 48),
                             (64, 64), (128, 128), (256, 256)])
print("icon.ico gerado")
