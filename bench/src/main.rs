use brotli::{enc::BrotliEncoderParams, BrotliCompress, Decompressor};
use std::io::{self, Read, Write};
use std::time::Instant;

fn main() -> io::Result<()> {
    let args: Vec<_> = std::env::args().collect();
    let mode = &args[1];
    let param: i32 = args[3].parse().unwrap();
    let n: usize = args[4].parse().unwrap();
    let output_size: usize = args[6].parse().unwrap();
    let mut input = Vec::new();
    io::stdin().read_to_end(&mut input)?;

    if mode == "encode" {
        let mut output = Vec::with_capacity(input.len() * 2 + 1024);
        for _ in 0..n {
            output.clear();
            let start = Instant::now();
            let params = BrotliEncoderParams {
                quality: param,
                lgwin: 22,
                size_hint: if args[2] == "rust-nohint" {
                    0
                } else {
                    input.len()
                },
                ..Default::default()
            };
            BrotliCompress(&mut input.as_slice(), &mut output, &params)?;
            eprintln!("{}", start.elapsed().as_nanos());
        }
        return io::stdout().write_all(&output);
    }

    let mut output = Vec::with_capacity(output_size);
    for _ in 0..n {
        output.clear();
        let start = Instant::now();
        Decompressor::new(input.as_slice(), 4096).read_to_end(&mut output)?;
        eprintln!("{}", start.elapsed().as_nanos());
    }
    io::stdout().write_all(&output)
}
