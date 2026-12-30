// The test harness with a page that has a history: a headless web view runs no page, so each step Back takes in it
// is the test's `app.pageStep` answer (true: the page went back).
import { host } from "nsh";
import "./Harness";
import { pageBack } from "../files/FilePreview";

pageBack.take = async () => Boolean(await host.call("app.pageStep"));
