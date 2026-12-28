package com.xiaomi.fitness.access.health_connect;

import android.app.Activity;
import android.health.connect.*;
import android.health.connect.datatypes.*;
import android.health.connect.datatypes.Record;
import android.health.connect.datatypes.units.*;
import android.os.Bundle;
import android.os.OutcomeReceiver;
import android.util.Log;
import android.widget.TextView;
import java.time.*;
import java.util.ArrayList;
import java.util.List;

/** Invented records for --ei days N (default 7), the same every run: no random, nobody's data. */
public class HealthConnectIntroductionActivity extends Activity {
  static final String[] WRITES = {"STEPS", "SLEEP", "HEART_RATE", "EXERCISE", "OXYGEN_SATURATION", "ACTIVE_CALORIES_BURNED", "DISTANCE"};
  TextView view;

  @Override protected void onCreate(Bundle state) {
    super.onCreate(state);
    setContentView(view = new TextView(this));
    view.setText("stub");
    String[] permissions = new String[WRITES.length];
    for (int i = 0; i < WRITES.length; i++) permissions[i] = "android.permission.health.WRITE_" + WRITES[i];
    requestPermissions(permissions, 1);
  }

  @Override public void onRequestPermissionsResult(int code, String[] permissions, int[] results) { write(getIntent().getIntExtra("days", 7)); }

  void write(int days) {
    ZoneId zone = ZoneId.systemDefault();
    LocalDate today = LocalDate.now(zone);
    Instant now = Instant.now();
    List<Record> out = new ArrayList<>();
    for (int d = 0; d < days; d++) {
      LocalDate day = today.minusDays(d);
      for (int h = 8; h < 20; h++) {
        Instant from = day.atTime(h, 0).atZone(zone).toInstant(), to = from.plusSeconds(1800);
        if (to.isAfter(now)) continue;
        out.add(new StepsRecord.Builder(meta(), from, to, 500 + 10 * (d % 5)).build());
        out.add(new DistanceRecord.Builder(meta(), from, to, Length.fromMeters(350)).build());
        out.add(new ActiveCaloriesBurnedRecord.Builder(meta(), from, to, Energy.fromCalories(20000)).build());
        List<HeartRateRecord.HeartRateSample> beats = new ArrayList<>();
        for (int m = 0; m < 30; m += 5) beats.add(new HeartRateRecord.HeartRateSample(70 + m, from.plusSeconds(m * 60L)));
        out.add(new HeartRateRecord.Builder(meta(), from, to, beats).build());
      }
      Instant bed = day.minusDays(1).atTime(23, 0).atZone(zone).toInstant(), up = day.atTime(7, 0).atZone(zone).toInstant();
      if (!up.isAfter(now)) {
        List<SleepSessionRecord.Stage> stages = List.of(
            new SleepSessionRecord.Stage(bed, bed.plusSeconds(3 * 3600), SleepSessionRecord.StageType.STAGE_TYPE_SLEEPING_LIGHT),
            new SleepSessionRecord.Stage(bed.plusSeconds(3 * 3600), bed.plusSeconds(5 * 3600), SleepSessionRecord.StageType.STAGE_TYPE_SLEEPING_DEEP),
            new SleepSessionRecord.Stage(bed.plusSeconds(5 * 3600), bed.plusSeconds(5 * 3600 + 1800), SleepSessionRecord.StageType.STAGE_TYPE_AWAKE),
            new SleepSessionRecord.Stage(bed.plusSeconds(5 * 3600 + 1800), up, SleepSessionRecord.StageType.STAGE_TYPE_SLEEPING_REM));
        out.add(new SleepSessionRecord.Builder(meta(), bed, up).setStages(stages).build());
        out.add(new OxygenSaturationRecord.Builder(meta(), bed.plusSeconds(3600), Percentage.fromValue(97)).build());
      }
      Instant run = day.atTime(18, 0).atZone(zone).toInstant();
      if (d % 3 == 1) out.add(new ExerciseSessionRecord.Builder(meta(), run, run.plusSeconds(1800), ExerciseSessionType.EXERCISE_SESSION_TYPE_RUNNING).build());
    }
    insert(out, 0);
  }

  void insert(List<Record> all, int from) {
    if (from >= all.size()) { view.setText("wrote " + all.size()); Log.i("HealthStub", "wrote " + all.size()); return; }
    int to = Math.min(all.size(), from + 500);
    getSystemService(HealthConnectManager.class).insertRecords(all.subList(from, to), getMainExecutor(), new OutcomeReceiver<InsertRecordsResponse, HealthConnectException>() {
      @Override public void onResult(InsertRecordsResponse r) { insert(all, to); }
      @Override public void onError(HealthConnectException e) { view.setText("failed " + e); Log.w("HealthStub", "failed", e); }
    });
  }

  static Metadata meta() {
    return new Metadata.Builder().setDevice(new Device.Builder().setType(Device.DEVICE_TYPE_FITNESS_BAND).build()).setRecordingMethod(Metadata.RECORDING_METHOD_AUTOMATICALLY_RECORDED).build();
  }
}
