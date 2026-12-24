import bgBlur from '../assets/bg.webp'
import bgSharp from '../assets/bg-sharp.webp'
import bgOriginal from '../assets/bg-sharp-original.webp'
import banaBlur from '../assets/bg-bana.webp'
import banaSharp from '../assets/bg-bana-sharp.webp'
import banaOriginal from '../assets/bg-bana-sharp-original.webp'
import bana2Blur from '../assets/bg-bana2.webp'
import bana2Sharp from '../assets/bg-bana2-sharp.webp'
import bana2Original from '../assets/bg-bana2-sharp-original.webp'
import photo86_3Blur from '../assets/photo86-3-blur.webp'
import photo86_3 from '../assets/photo86-3.webp'
import photo86_3Original from '../assets/photo86-3-original.webp'
import photo86_7Blur from '../assets/photo86-7-blur.webp'
import photo86_7 from '../assets/photo86-7.webp'
import photo86_7Original from '../assets/photo86-7-original.webp'
import photo86_2Blur from '../assets/photo86-2-blur.webp'
import photo86_2 from '../assets/photo86-2.webp'
import photo86_2Original from '../assets/photo86-2-original.webp'
import photo86_8Blur from '../assets/photo86-8-blur.webp'
import photo86_8 from '../assets/photo86-8.webp'
import photo86_8Original from '../assets/photo86-8-original.webp'
import photo86_5Blur from '../assets/photo86-5-blur.webp'
import photo86_5 from '../assets/photo86-5.webp'
import photo86_5Original from '../assets/photo86-5-original.webp'
import photo86_6Blur from '../assets/photo86-6-blur.webp'
import photo86_6 from '../assets/photo86-6.webp'
import photo86_6Original from '../assets/photo86-6-original.webp'

export interface Variants {
  blur: string
  sharp: string
  original: string
}

export interface Photo {
  id: string
  group: string
  label: string
  light: Variants
  dark: Variants
}

const same = (variants: Variants) => ({ light: variants, dark: variants })

export const PHOTOS: Photo[] = [
  { id: 'sleep', group: 'shirobana', label: '睡颜', ...same({ blur: bgBlur, sharp: bgSharp, original: bgOriginal }) },
  { id: 'bana', group: 'shirobana', label: '伸手', ...same({ blur: banaBlur, sharp: banaSharp, original: banaOriginal }) },
  { id: 'bana2', group: 'shirobana', label: '海边', ...same({ blur: bana2Blur, sharp: bana2Sharp, original: bana2Original }) },
  { id: '86-3', group: '86', label: '小憩', ...same({ blur: photo86_3Blur, sharp: photo86_3, original: photo86_3Original }) },
  { id: '86-7', group: '86', label: '窗边', ...same({ blur: photo86_7Blur, sharp: photo86_7, original: photo86_7Original }) },
  { id: '86-2', group: '86', label: '伞下', ...same({ blur: photo86_2Blur, sharp: photo86_2, original: photo86_2Original }) },
  { id: '86-8', group: '86', label: '驾驶', ...same({ blur: photo86_8Blur, sharp: photo86_8, original: photo86_8Original }) },
  { id: '86-5', group: '86', label: '怀中', ...same({ blur: photo86_5Blur, sharp: photo86_5, original: photo86_5Original }) },
  { id: '86-6', group: '86', label: '倚靠', ...same({ blur: photo86_6Blur, sharp: photo86_6, original: photo86_6Original }) },
]

export const DEFAULT_PHOTO = PHOTOS[0].id
export const PHOTO_GROUPS = [...new Set(PHOTOS.map(photo => photo.group))]
export const findPhoto = (id: string): Photo => PHOTOS.find(photo => photo.id === id) ?? PHOTOS[0]

export function backgroundUrl(id: string, dark: boolean, blurred: boolean, original: boolean): string {
  const variants = dark ? findPhoto(id).dark : findPhoto(id).light
  return blurred ? variants.blur : original ? variants.original : variants.sharp
}
