-- lan-element.applescript ID [scroll]: the words in Mewla's element whose AXIdentifier is ID (a Settings group), in whichever
-- window holds it, scrolled into view first when asked; an error when there is none.
on run argv
  set elementID to item 1 of argv
  tell application "System Events" to tell application process "Mewla"
    repeat with candidate in windows
      repeat with controlRef in (entire contents of candidate)
        set identifier to missing value
        try
          set identifier to value of attribute "AXIdentifier" of controlRef
        end try
        if identifier is elementID then
          if (count of argv) > 1 then
            try
              perform action "AXScrollToVisible" of controlRef
            end try
          end if
          set found to ""
          repeat with part in (entire contents of controlRef)
            try
              set found to found & (value of part as text) & linefeed
            end try
            try
              set found to found & (description of part as text) & linefeed
            end try
          end repeat
          return found
        end if
      end repeat
    end repeat
    error "No element " & elementID
  end tell
end run
