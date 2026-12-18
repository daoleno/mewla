package com.longbridge.nsh;

import android.util.Log;

/**
 * Mewla's way into NSH's launcher for packaged apps: {@code NshView.loadAssetBundle(dir, true)} runs a newer signed
 * package of the app's code (an OTA update that {@code nsh/updater}'s {@code downloadPackage} left in
 * {@code files/nsh/<app id>/updates}) when it verifies, on trial, and goes back to the bundled code when it fails
 * (docs/ci-release.md#ota-updates). NSH 0.10 gives that only to its own {@code AppActivity}, package-private; an
 * embedding host has no public call for it yet (upstream request: https://github.com/longbridge/nsh/issues/6671). This class sits in NSH's
 * package to reach it. A newer NSH that changes or drops the method fails this file's compilation, so the change
 * cannot ship unnoticed; a runtime mismatch falls back to the bundled code.
 */
public final class MewlaLaunch {
    private MewlaLaunch() {}

    /**
     * Loads {@code dir} from the APK's assets through the packaged-app launcher. False when it could not: the caller
     * then loads the bundled code itself.
     */
    public static boolean loadWithPackages(NshView view, String dir) {
        try {
            return view.loadAssetBundle(dir, true);
        } catch (LinkageError e) {
            Log.e("mewla", "OTA: NSH's packaged-app launcher is not there; running the bundled code", e);
            return false;
        }
    }
}
