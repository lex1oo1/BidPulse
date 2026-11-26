defmodule BidpulseContracts.MixProject do
  use Mix.Project

  def project do
    [
      app: :bidpulse_contracts,
      version: "0.1.0",
      elixir: "~> 1.16",
      start_permanent: Mix.env() == :prod,
      deps: deps()
    ]
  end

  def application do
    [
      extra_applications: [:logger]
    ]
  end

  defp deps do
    [
      {:protobuf, "~> 0.17.1"},
      {:grpc, "~> 1.1"}
    ]
  end
end
