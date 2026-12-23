-- lan-words.applescript: every word on Mewla's windows, one element a line, shown or scrolled away. Read whole, because
-- only what has a role of its own (a text, a button, a heading) is an accessibility element in NSH: a plain group with a
-- testID, such as a Settings section, is not there to be found.
on run
  set found to ""
  tell application "System Events" to tell application process "Mewla"
    set candidates to every window
    repeat with candidate in candidates
      -- Into a variable first: over the expression itself every part is a reference none of whose attributes can be read.
      set parts to entire contents of candidate
      repeat with part in parts
        try
          set found to found & (value of part as text) & linefeed
        end try
        try
          set found to found & (description of part as text) & linefeed
        end try
      end repeat
    end repeat
  end tell
  return found
end run
