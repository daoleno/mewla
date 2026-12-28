import type { ImageAsset } from "nsh";
import p05 from "../assets/pets/p05/paws.webp";
import p11 from "../assets/pets/p11/paws.webp";
import p12 from "../assets/pets/p12/paws.webp";
import p13 from "../assets/pets/p13/paws.webp";
import p14 from "../assets/pets/p14/paws.webp";
import p15 from "../assets/pets/p15/paws.webp";

/** Each pet's paws, cut from its nap on the same canvas (client/scripts/pet-paws.py): they hang over the edge it lies on. */
export const PAWS: Record<string, ImageAsset> = { p05, p11, p12, p13, p14, p15 };
export { default as NEWS } from "../assets/pets/news.webp";
