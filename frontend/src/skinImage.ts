import { buf as crc } from 'crc-32'
import { APIError, type Model } from './api'

export type Texture = HTMLCanvasElement
export async function decode(blob: Blob): Promise<Texture> {
  const image = await createImageBitmap(blob, {
    colorSpaceConversion: 'none',
    imageOrientation: 'none',
  }).catch(() => {
    throw new APIError('skin_png')
  })
  try {
    const canvas = document.createElement('canvas')
    canvas.width = image.width
    canvas.height = image.height
    if (canvas.width !== 64 || ![32, 64].includes(canvas.height)) throw new APIError('skin_size')
    canvas.getContext('2d', { willReadFrequently: true })!.drawImage(image, 0, 0)
    return canvas
  } finally {
    image.close()
  }
}
export async function readPNG(file: File, maxBytes: number) {
  if (file.size > maxBytes) throw new APIError('skin_too_large')
  const bytes = new Uint8Array(await file.arrayBuffer())
  const view = new DataView(bytes.buffer)
  if (
    bytes.length < 45 ||
    ![137, 80, 78, 71, 13, 10, 26, 10].every((b, i) => bytes[i] === b) ||
    view.getUint32(8) !== 13 ||
    view.getUint32(12) !== 0x49484452
  )
    throw new APIError('skin_png')
  if (view.getUint32(16) !== 64 || ![32, 64].includes(view.getUint32(20))) throw new APIError('skin_size')
  let hasData = false
  for (let i = 8; i + 12 <= bytes.length;) {
    const end = i + 8 + view.getUint32(i)
    const name = String.fromCharCode(...bytes.subarray(i + 4, i + 8))
    if (end + 4 > bytes.length || crc(bytes.subarray(i + 4, end)) >>> 0 !== view.getUint32(end))
      throw new APIError('skin_png')
    if (['acTL', 'fcTL', 'fdAT'].includes(name)) throw new APIError('skin_animated')
    if (name === 'IDAT') hasData = true
    if (name === 'IEND') {
      if (hasData && end === i + 8 && end + 4 === bytes.length) return decode(file)
      break
    }
    i = end + 4
  }
  throw new APIError('skin_png')
}
export function checkBase(image: Texture, model: Model) {
  const legacy = image.height === 32
  if (model === 'slim' && legacy) throw new APIError('skin_model')
  const pixels = image.getContext('2d')!.getImageData(0, 0, 64, image.height).data
  const arm = model === 'slim' ? 3 : 4
  const parts = [
    [0, 0, 8, 8, 8],
    [16, 16, 8, 12, 4],
    [0, 16, 4, 12, 4],
    [40, 16, arm, 12, 4],
  ]
  if (!legacy) parts.push([16, 48, 4, 12, 4], [32, 48, arm, 12, 4])
  let blank = true
  // Top/bottom then the four sides. Leave overlays transparent.
  for (const [x, y, w, h, d] of parts)
    for (const [u, v, width, height] of [
      [x + d, y, 2 * w, d],
      [x, y + d, 2 * (w + d), h],
    ]) {
      for (let j = v; j < v + height; j++)
        for (let i = u; i < u + width; i++) {
          const k = (j * 64 + i) * 4
          if (pixels[k + 3] !== 255) throw new APIError('skin_base')
          if (pixels[k] !== pixels[32] || pixels[k + 1] !== pixels[33] || pixels[k + 2] !== pixels[34])
            blank = false
        }
    }
  if (blank) throw new APIError('skin_blank')
}
export function example() {
  const texture = document.createElement('canvas')
  texture.width = texture.height = 64
  const c = texture.getContext('2d')!
  const fill = (color: string, x: number, y: number, w: number, h: number) => {
    c.fillStyle = color
    c.fillRect(x, y, w, h)
  }
  const hair = '#513842',
    face = '#ffcc9e',
    jacket = '#148e83',
    zip = '#ffb85b',
    boots = '#293842'
  fill(hair, 0, 0, 32, 16)
  fill(face, 8, 10, 8, 6)
  fill(face, 7, 12, 10, 2)
  fill(hair, 8, 10, 2, 2)
  fill(hair, 10, 10, 3, 1)
  fill(hair, 15, 10, 1, 2)
  fill(hair, 9, 12, 1, 2)
  fill(hair, 14, 12, 1, 2)
  fill('#e3906f', 11, 14, 2, 1)
  for (const [x, y] of [
    [0, 16],
    [16, 48],
  ]) {
    fill('#40586b', x, y, 16, 16)
    fill(boots, x, y + 12, 16, 4)
    fill('#dedcc3', x, y + 15, 16, 1)
  }
  fill(jacket, 16, 16, 40, 16)
  fill('#46c2a4', 20, 20, 8, 4)
  fill(boots, 23, 20, 2, 12)
  fill(zip, 20, 20, 8, 2)
  fill(zip, 25, 22, 2, 4)
  for (const [x, y] of [
    [40, 16],
    [32, 48],
  ]) {
    fill(jacket, x, y, 16, 16)
    fill('#54c4af', x, y + 6, 16, 2)
    fill(boots, x, y + 12, 16, 1)
    fill(face, x, y + 13, 16, 3)
  }
  fill(jacket, 32, 8, 32, 2)
  fill('#4cbfa1', 40, 8, 8, 1)
  fill(zip, 43, 9, 2, 1)
  return texture
}
export function flatPreview(image: Texture, model: Model) {
  const canvas = document.createElement('canvas')
  canvas.width = 16
  canvas.height = 32
  const c = canvas.getContext('2d')!
  const w = model === 'slim' ? 3 : 4
  const modern = image.height === 64
  const draw = (
    sx: number,
    sy: number,
    width: number,
    height: number,
    x: number,
    y: number,
    overlayX: number,
    overlayY: number,
    mirror = false,
  ) => {
    c.save()
    if (mirror) {
      c.translate(16, 0)
      c.scale(-1, 1)
    }
    c.drawImage(image, sx, sy, width, height, x, y, width, height)
    if (modern || sy === 8) c.drawImage(image, overlayX, overlayY, width, height, x, y, width, height)
    c.restore()
  }
  draw(8, 8, 8, 8, 4, 0, 40, 8)
  draw(20, 20, 8, 12, 4, 8, 20, 36)
  draw(4, 20, 4, 12, 4, 20, 4, 36)
  draw(44, 20, w, 12, 4 - w, 8, 44, 36)
  if (modern) {
    draw(20, 52, 4, 12, 8, 20, 4, 52)
    draw(36, 52, w, 12, 12, 8, 52, 52)
  } else {
    draw(4, 20, 4, 12, 4, 20, 0, 0, true)
    draw(44, 20, 4, 12, 0, 8, 0, 0, true)
  }
  return canvas.toDataURL()
}
