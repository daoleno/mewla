//! NSH's TSX compiler for the Go daemon, as WebAssembly (daemon/genui/compile.go runs it with wazero):
//! `alloc` the name and the source, `compile(name, source)` returns 0 with the module's code or 1 with the error (a
//! code frame), which `result_ptr` / `result_len` point at until the next call.
use std::cell::RefCell;

mod props;

thread_local! { static OUT: RefCell<Vec<u8>> = const { RefCell::new(Vec::new()) }; }

#[unsafe(no_mangle)]
pub extern "C" fn alloc(len: usize) -> *mut u8 {
    let mut v = Vec::<u8>::with_capacity(len);
    let p = v.as_mut_ptr();
    std::mem::forget(v);
    p
}

/// # Safety
/// `ptr` and `len` are what `alloc` gave.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn dealloc(ptr: *mut u8, len: usize) {
    unsafe { drop(Vec::from_raw_parts(ptr, 0, len)) };
}

/// # Safety
/// The pointers are `alloc`'s, holding `name_len` and `src_len` bytes of UTF-8.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn compile(name: *const u8, name_len: usize, src: *const u8, src_len: usize) -> u32 {
    let name = String::from_utf8_lossy(unsafe { std::slice::from_raw_parts(name, name_len) }).into_owned();
    let src = String::from_utf8_lossy(unsafe { std::slice::from_raw_parts(src, src_len) }).into_owned();
    // The UI sets the cards may import: nsh's own and nsh/base (with Plot).
    let registry = nsh_base::registry();
    let sets = [(&registry).into()];
    let (code, text) = match nsh_bundler::compile_module(&name, &src, &sets) {
        Ok(js) => match props::unknown_props(&name, &src, &registry) {
            problems if problems.is_empty() => (0, js),
            problems => (1, problems.join("\n")),
        },
        Err(e) => (1, e),
    };
    OUT.with(|o| *o.borrow_mut() = text.into_bytes());
    code
}

#[unsafe(no_mangle)]
pub extern "C" fn result_ptr() -> *const u8 {
    OUT.with(|o| o.borrow().as_ptr())
}

#[unsafe(no_mangle)]
pub extern "C" fn result_len() -> usize {
    OUT.with(|o| o.borrow().len())
}
