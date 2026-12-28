//! Client of the local API of sitkad: JSON over HTTP on a Unix socket or a Windows pipe.

use std::io::{ErrorKind, Read, Write};

use serde::Serialize;
use serde_json::Value;

#[derive(Debug, Serialize)]
pub struct Error {
    /// `stopped`, `denied` or `failed`
    kind: &'static str,
    message: String,
}

impl Error {
    pub fn failed(message: impl ToString) -> Self {
        Self { kind: "failed", message: message.to_string() }
    }
}

impl From<std::io::Error> for Error {
    fn from(e: std::io::Error) -> Self {
        let kind = match e.kind() {
            ErrorKind::NotFound | ErrorKind::ConnectionRefused => "stopped",
            ErrorKind::PermissionDenied => "denied",
            _ => "failed",
        };
        Self { kind, message: e.to_string() }
    }
}

#[cfg(unix)]
fn connect() -> std::io::Result<impl Read + Write> {
    let path = std::env::var("SITKA_SOCKET").unwrap_or_else(|_| "/run/sitka/sitkad.sock".into());
    std::os::unix::net::UnixStream::connect(path)
}

/// Only administrators can create pipes under this name, so nobody else can pose as
/// the service. It learns who we are but cannot act on our behalf.
#[cfg(windows)]
fn connect() -> std::io::Result<impl Read + Write> {
    use std::os::windows::fs::OpenOptionsExt;
    const PIPE: &str = r"\\.\pipe\ProtectedPrefix\Administrators\Sitka\sitkad";
    const SECURITY_IDENTIFICATION: u32 = 1 << 16;
    const ERROR_PIPE_BUSY: i32 = 231;
    let mut attempts = 0;
    loop {
        let pipe = std::fs::OpenOptions::new()
            .read(true)
            .write(true)
            .security_qos_flags(SECURITY_IDENTIFICATION)
            .open(PIPE);
        match pipe {
            Err(e) if e.raw_os_error() == Some(ERROR_PIPE_BUSY) && attempts < 100 => attempts += 1,
            other => return other,
        }
        std::thread::sleep(std::time::Duration::from_millis(20));
    }
}

pub fn call(name: &str, request: &Value) -> Result<Value, Error> {
    exchange(connect()?, name, request)
}

/// HTTP/1.0 keeps this simple: the answer is not chunked and ends with the connection.
fn exchange(mut stream: impl Read + Write, name: &str, request: &Value) -> Result<Value, Error> {
    let body = request.to_string();
    write!(stream, "POST /{name} HTTP/1.0\r\nHost: sitkad\r\nContent-Length: {}\r\n\r\n{body}", body.len())?;
    let mut answer = Vec::new();
    stream.read_to_end(&mut answer)?;
    let end = answer.windows(4).position(|w| w == b"\r\n\r\n");
    let (head, body) = answer.split_at(end.ok_or_else(|| Error::failed("sitkad did not answer"))? + 4);
    let value: Value = serde_json::from_slice(body).map_err(Error::failed)?;
    if head.split(|b| *b == b' ').nth(1) == Some(b"200") {
        return Ok(value);
    }
    Err(Error::failed(value["error"].as_str().unwrap_or("sitkad refused the request")))
}

#[cfg(all(test, unix))]
mod tests {
    use super::*;
    use serde_json::json;
    use std::os::unix::net::UnixStream;

    fn answer(response: &'static str) -> (Result<Value, Error>, String) {
        let (ours, mut theirs) = UnixStream::pair().unwrap();
        let server = std::thread::spawn(move || {
            let mut got = String::new();
            let mut buf = [0; 1024];
            while !got.ends_with('}') {
                let n = theirs.read(&mut buf).unwrap();
                got.push_str(std::str::from_utf8(&buf[..n]).unwrap());
            }
            theirs.write_all(response.as_bytes()).unwrap();
            got
        });
        let result = exchange(ours, "up", &json!({"network": "мережа"}));
        (result, server.join().unwrap())
    }

    #[test]
    fn sends_and_receives() {
        let (result, sent) = answer("HTTP/1.0 200 OK\r\nX: y\r\n\r\n{\"ip\":\"10.7.0.1\"}\n");
        assert_eq!(result.unwrap(), json!({"ip": "10.7.0.1"}));
        assert!(sent.starts_with("POST /up HTTP/1.0\r\n"));
        assert!(sent.contains("Content-Length: 26\r\n"), "{sent}"); // bytes, not letters
    }

    #[test]
    fn reports_errors() {
        let (result, _) = answer("HTTP/1.0 400 Bad Request\r\n\r\n{\"error\":\"no such network\"}");
        assert_eq!(result.unwrap_err().message, "no such network");
        assert_eq!(answer("").0.unwrap_err().kind, "failed");
    }
}
