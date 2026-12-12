-- lan-button.applescript WINDOW ID: press the button whose AXIdentifier is ID in Mewla's window WINDOW. The main window's
-- title bar is hidden and its title is empty (the window list shows "720x560 ;"), so a window named WINDOW is tried first
-- and, when there is none, every window of the process is searched for the button.
on run argv
  set {windowName, buttonID} to argv
  tell application "System Events" to tell application process "Mewla"
    set candidates to {}
    try
      set candidates to {window windowName}
    end try
    if (count of candidates) is 0 then set candidates to every window
    set seen to ""
    repeat with candidate in candidates
      set controls to entire contents of candidate
      set seen to seen & "[" & (name of candidate as text) & ": " & (count of controls) & " controls] "
      repeat with controlRef in controls
        set identifier to missing value
        try
          set identifier to value of attribute "AXIdentifier" of controlRef
        end try
        if identifier is buttonID then
          if role of controlRef is not in {"AXButton", "AXRadioButton", "AXTab"} then error "Expected a button, not " & (role of controlRef)
          if not (enabled of controlRef) then error "Button is disabled"
          perform action "AXPress" of controlRef
          return "AXPress delivered to " & buttonID
        end if
      end repeat
    end repeat
    error "Button is missing: " & buttonID & " in " & (count of candidates) & " window(s) " & seen
  end tell
end run
