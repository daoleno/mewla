// A homepage picture's scene (scene.ts). Never bundled: App.tsx is the app's entry and does not import this.
import "./clock"; // first: the app reads the clock as it loads
import "../seed";
import "../../App";
import { playStore } from "./scene";

playStore("tickets");
