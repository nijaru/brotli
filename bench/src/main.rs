use brotli::{enc::BrotliEncoderParams, BrotliCompress};
use std::io::{self, Read, Write};
use std::time::Instant;

fn main() -> io::Result<()> {
    let args: Vec<_> = std::env::args().collect();
    let q = args[2].parse().unwrap();
    let n: usize = args[3].parse().unwrap();
    let mut input = Vec::new();
    io::stdin().read_to_end(&mut input)?;
    let mut output = Vec::with_capacity(input.len() * 2 + 1024);
    for _ in 0..n {
        output.clear();
        let start = Instant::now();
        let params = BrotliEncoderParams {
            quality: q,
            lgwin: 22,
            size_hint: input.len(),
            ..Default::default()
        };
        BrotliCompress(&mut input.as_slice(), &mut output, &params)?;
        eprintln!("{}", start.elapsed().as_nanos());
    }
    io::stdout().write_all(&output)
}
