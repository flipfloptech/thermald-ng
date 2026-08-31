{
  description = "Next-Gen CPU Temperature Monitor and Frequency Throttler";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs =
    { self, nixpkgs }:
    let
      systems = [
        "x86_64-linux"
        "aarch64-linux"
      ];
      forAllSystems = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});
    in
    {
      packages = forAllSystems (pkgs: rec {
        thermald-ng = pkgs.buildGoModule {
          pname = "thermald-ng";
          version = "0.1.0";
          src = self;
          vendorHash = null; # no external dependencies

          # The flake source has no .git, so Go cannot embed VCS info itself;
          # stamp the revision flakes track ("-dirty" when the tree is dirty).
          ldflags = [ "-X main.version=${self.shortRev or (self.dirtyShortRev or "unknown")}" ];

          meta = {
            description = "Next-Gen CPU Temperature Monitor and Frequency Throttler";
            homepage = "https://github.com/flipfloptech/thermald-ng";
            mainProgram = "thermald-ng";
            platforms = nixpkgs.lib.platforms.linux;
          };
        };
        default = thermald-ng;
      });

      nixosModules = rec {
        thermald-ng =
          { pkgs, lib, ... }:
          {
            imports = [ ./thermald-ng.nix ];
            services.thermald-ng.package = lib.mkDefault self.packages.${pkgs.stdenv.hostPlatform.system}.thermald-ng;
          };
        default = thermald-ng;
      };

      devShells = forAllSystems (pkgs: {
        default = pkgs.mkShell {
          buildInputs = [
            pkgs.go
            pkgs.go-task
          ];
        };
      });
    };
}
